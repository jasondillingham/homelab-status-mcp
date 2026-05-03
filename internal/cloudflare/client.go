// Package cloudflare is a thin client for Cloudflare's REST API. We cover
// only the read-only endpoints the homelab-mcp tools need — listing zones,
// pages projects, etc. The full Cloudflare API is huge; we add endpoints
// here as MCP tools demand.
//
// Auth uses an API token (Bearer). API tokens are scoped (e.g. "Zone Read,
// Pages Read") and revocable, which is the right default for a homelab
// observability MCP. We deliberately don't support the older API key /
// email pair because it has account-wide access.
//
// Credentials are read from environment variables to keep them out of MCP
// tool inputs:
//
//	CLOUDFLARE_API_TOKEN
package cloudflare

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

const apiBase = "https://api.cloudflare.com/client/v4"

// EnvCredentials reads CLOUDFLARE_API_TOKEN from the environment. Returns
// an error if it's missing.
func EnvCredentials() (token string, err error) {
	token = strings.TrimSpace(os.Getenv("CLOUDFLARE_API_TOKEN"))
	if token == "" {
		return "", fmt.Errorf("cloudflare integration requires CLOUDFLARE_API_TOKEN in environment — generate a scoped token at dash.cloudflare.com/profile/api-tokens with Zone Read permission and set the env var where the MCP server runs")
	}
	return token, nil
}

type Client struct {
	token string
	http  *http.Client
}

func NewClient(token string) *Client {
	return &Client{
		token: token,
		http:  &http.Client{Timeout: 15 * time.Second},
	}
}

// Zone is one row from the /zones endpoint.
type Zone struct {
	ID                string   `json:"id"`
	Name              string   `json:"name"`
	Status            string   `json:"status"`
	Type              string   `json:"type,omitempty"`
	Plan              string   `json:"plan,omitempty"`
	NameServers       []string `json:"name_servers,omitempty"`
	OriginalNS        []string `json:"original_name_servers,omitempty"`
	CreatedOn         string   `json:"created_on,omitempty"`
	ModifiedOn        string   `json:"modified_on,omitempty"`
	ActivatedOn       string   `json:"activated_on,omitempty"`
	DevelopmentMode   int      `json:"development_mode_seconds_remaining,omitempty"`
}

// ListZones fetches all zones the API token has visibility into. Paginates
// through results — Cloudflare returns up to 50 per page by default.
func (c *Client) ListZones(ctx context.Context) ([]Zone, error) {
	var out []Zone
	page := 1
	for {
		zones, totalPages, err := c.fetchZonePage(ctx, page)
		if err != nil {
			return nil, err
		}
		out = append(out, zones...)
		if page >= totalPages {
			break
		}
		page++
	}
	return out, nil
}

func (c *Client) fetchZonePage(ctx context.Context, page int) ([]Zone, int, error) {
	q := url.Values{}
	q.Set("page", fmt.Sprintf("%d", page))
	q.Set("per_page", "50")
	target := apiBase + "/zones?" + q.Encode()

	body, err := c.get(ctx, target)
	if err != nil {
		return nil, 0, err
	}

	var parsed struct {
		Success bool          `json:"success"`
		Errors  []apiError    `json:"errors"`
		Result  []rawZone     `json:"result"`
		ResultInfo struct {
			Page       int `json:"page"`
			PerPage    int `json:"per_page"`
			TotalPages int `json:"total_pages"`
			Count      int `json:"count"`
			TotalCount int `json:"total_count"`
		} `json:"result_info"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, 0, fmt.Errorf("parse zones response: %w (body: %s)", err, string(body))
	}
	if !parsed.Success {
		return nil, 0, fmt.Errorf("cloudflare zones API: %s", apiErrorString(parsed.Errors))
	}

	zones := make([]Zone, 0, len(parsed.Result))
	for _, z := range parsed.Result {
		zones = append(zones, Zone{
			ID:              z.ID,
			Name:            z.Name,
			Status:          z.Status,
			Type:            z.Type,
			Plan:            z.Plan.Name,
			NameServers:     z.NameServers,
			OriginalNS:      z.OriginalNS,
			CreatedOn:       z.CreatedOn,
			ModifiedOn:      z.ModifiedOn,
			ActivatedOn:     z.ActivatedOn,
			DevelopmentMode: z.DevelopmentMode,
		})
	}
	totalPages := parsed.ResultInfo.TotalPages
	if totalPages == 0 {
		totalPages = 1
	}
	return zones, totalPages, nil
}

func (c *Client) get(ctx context.Context, target string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", target, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("cloudflare request: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusUnauthorized {
		return nil, fmt.Errorf("cloudflare returned 401 — verify CLOUDFLARE_API_TOKEN is valid and has the required scope")
	}
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("cloudflare HTTP %d: %s", resp.StatusCode, string(body))
	}
	return body, nil
}

type rawZone struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Status      string   `json:"status"`
	Type        string   `json:"type"`
	Plan        struct {
		Name string `json:"name"`
	} `json:"plan"`
	NameServers     []string `json:"name_servers"`
	OriginalNS      []string `json:"original_name_servers"`
	CreatedOn       string   `json:"created_on"`
	ModifiedOn      string   `json:"modified_on"`
	ActivatedOn     string   `json:"activated_on"`
	DevelopmentMode int      `json:"development_mode_seconds_remaining"`
}

type apiError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func apiErrorString(errs []apiError) string {
	if len(errs) == 0 {
		return "unknown error"
	}
	parts := make([]string, len(errs))
	for i, e := range errs {
		parts[i] = fmt.Sprintf("%d: %s", e.Code, e.Message)
	}
	return strings.Join(parts, "; ")
}
