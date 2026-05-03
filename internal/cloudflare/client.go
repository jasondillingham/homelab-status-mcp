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

// maxResponseBytes caps every response body we read. Cloudflare responses
// are small JSON; a 50 MB body would mean either a misconfigured proxy or
// a compromised endpoint trying to OOM the MCP.
const maxResponseBytes = 50 << 20

// maxPages caps pagination loops (ListZones, ListDNSRecords). 50 pages at
// 100 records/page = 5,000 records — well past any realistic homelab. If
// you legitimately have more, raise the cap; we'd rather surface that
// edge case explicitly than block forever.
const maxPages = 50

// readCapped is io.ReadAll with a hard byte limit. Reads one byte past the
// cap so we can detect overflow versus an exact-fit response.
func readCapped(r io.Reader) ([]byte, error) {
	buf, err := io.ReadAll(io.LimitReader(r, maxResponseBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(buf)) > maxResponseBytes {
		return nil, fmt.Errorf("response exceeded %d-byte cap", maxResponseBytes)
	}
	return buf, nil
}

// errBodyMax caps how much of the upstream body we splice into error
// messages. A 50 MB unparseable body should produce a short, useful
// diagnostic — not flood the audit log and MCP transcript.
const errBodyMax = 512

func truncForError(b []byte) string {
	if len(b) <= errBodyMax {
		return string(b)
	}
	return string(b[:errBodyMax]) + "...[truncated]"
}

// EnvCredentials reads CLOUDFLARE_API_TOKEN from the environment. Returns
// an error if it's missing.
func EnvCredentials() (token string, err error) {
	token = strings.TrimSpace(os.Getenv("CLOUDFLARE_API_TOKEN"))
	if token == "" {
		return "", fmt.Errorf("cloudflare integration requires CLOUDFLARE_API_TOKEN in environment — generate a scoped token at dash.cloudflare.com/profile/api-tokens with Zone Read permission and set the env var where the MCP server runs")
	}
	return token, nil
}

// EnvAccountID reads CLOUDFLARE_ACCOUNT_ID from the environment. Optional —
// callers that don't set it can use ResolveAccountID to pick the first
// account the token can see.
func EnvAccountID() string {
	return strings.TrimSpace(os.Getenv("CLOUDFLARE_ACCOUNT_ID"))
}

type Client struct {
	token   string
	apiBase string // overridable via WithBaseURL for tests; defaults to package apiBase
	http    *http.Client
}

func NewClient(token string) *Client {
	return &Client{
		token:   token,
		apiBase: apiBase,
		http:    newHTTPClient(),
	}
}

// WithBaseURL overrides the API base URL. Intended for tests against
// httptest servers — production callers should not use this.
func (c *Client) WithBaseURL(base string) *Client {
	c.apiBase = strings.TrimRight(base, "/")
	return c
}

// newHTTPClient refuses to follow redirects. Cloudflare's v4 API doesn't
// redirect, but a compromised DNS / TLS path could redirect us into
// internal services. Belt-and-suspenders: Go strips Authorization on
// cross-host redirects since 1.7, but blocking the follow entirely is
// stricter and removes any ambiguity about what we're talking to.
func newHTTPClient() *http.Client {
	return &http.Client{
		Timeout: 15 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// Zone is the flattened MCP-facing shape of one /zones entry. Plan is a
// plain string here even though Cloudflare's wire format nests it as
// {plan: {name: ...}} — the rawZone → Zone conversion in fetchZonePage
// pulls the .Name out so callers see the simple field. Important: do NOT
// json.Unmarshal Zone directly from a raw Cloudflare response — only
// through rawZone — or Plan will be empty.
type Zone struct {
	ID              string   `json:"id"`
	Name            string   `json:"name"`
	Status          string   `json:"status"`
	Type            string   `json:"type,omitempty"`
	Plan            string   `json:"plan,omitempty"`
	NameServers     []string `json:"name_servers,omitempty"`
	OriginalNS      []string `json:"original_name_servers,omitempty"`
	CreatedOn       string   `json:"created_on,omitempty"`
	ModifiedOn      string   `json:"modified_on,omitempty"`
	ActivatedOn     string   `json:"activated_on,omitempty"`
	DevelopmentMode int      `json:"development_mode_seconds_remaining,omitempty"`
}

// ListZones fetches all zones the API token has visibility into. Paginates
// through results — Cloudflare returns up to 50 per page by default. Stops
// at maxPages to bound memory + latency on accounts with thousands of
// zones; the truncation surfaces as a fmt.Errorf.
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
		if page >= maxPages {
			return nil, fmt.Errorf("zones list exceeded %d pages — refusing to load all %d pages to avoid memory blowup; raise maxPages in cloudflare/client.go if you legitimately need more", maxPages, totalPages)
		}
		page++
	}
	return out, nil
}

func (c *Client) fetchZonePage(ctx context.Context, page int) ([]Zone, int, error) {
	q := url.Values{}
	q.Set("page", fmt.Sprintf("%d", page))
	q.Set("per_page", "50")
	target := c.apiBase + "/zones?" + q.Encode()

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
		return nil, 0, fmt.Errorf("parse zones response: %w (body: %s)", err, truncForError(body))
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
	body, err := readCapped(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusUnauthorized {
		return nil, fmt.Errorf("cloudflare returned 401 — verify CLOUDFLARE_API_TOKEN is valid and has the required scope")
	}
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("cloudflare HTTP %d: %s", resp.StatusCode, truncForError(body))
	}
	return body, nil
}

// Account is one entry from /accounts.
type Account struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// ResolveAccountID returns the first account the token can see — callers
// that didn't set CLOUDFLARE_ACCOUNT_ID can use this to discover one.
// Returns an error if the token has no account access (some scoped tokens
// are zone-only and can't list accounts).
func (c *Client) ResolveAccountID(ctx context.Context) (string, error) {
	body, err := c.get(ctx, c.apiBase+"/accounts?per_page=50")
	if err != nil {
		return "", fmt.Errorf("list accounts: %w", err)
	}
	var parsed struct {
		Success bool       `json:"success"`
		Errors  []apiError `json:"errors"`
		Result  []Account  `json:"result"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return "", fmt.Errorf("parse accounts: %w", err)
	}
	if !parsed.Success {
		return "", fmt.Errorf("cloudflare accounts API: %s", apiErrorString(parsed.Errors))
	}
	if len(parsed.Result) == 0 {
		return "", fmt.Errorf("token has no account access — generate a token with Account scope, or set CLOUDFLARE_ACCOUNT_ID explicitly")
	}
	return parsed.Result[0].ID, nil
}

// PagesProject is one Cloudflare Pages project.
type PagesProject struct {
	Name             string             `json:"name"`
	ID               string             `json:"id"`
	Domains          []string           `json:"domains,omitempty"`
	Subdomain        string             `json:"subdomain,omitempty"`
	ProductionBranch string             `json:"production_branch,omitempty"`
	CreatedOn        string             `json:"created_on,omitempty"`
	LatestDeployment *PagesDeployment   `json:"latest_deployment,omitempty"`
}

// PagesDeployment is the latest deployment summary for a project.
type PagesDeployment struct {
	ID            string `json:"id"`
	URL           string `json:"url,omitempty"`
	Environment   string `json:"environment,omitempty"`
	CreatedOn     string `json:"created_on,omitempty"`
	LatestStage   string `json:"latest_stage,omitempty"`
	LatestStatus  string `json:"latest_status,omitempty"`
}

// ListPagesProjects fetches Pages projects under the given account.
func (c *Client) ListPagesProjects(ctx context.Context, accountID string) ([]PagesProject, error) {
	if accountID == "" {
		return nil, fmt.Errorf("account_id is required")
	}
	target := fmt.Sprintf("%s/accounts/%s/pages/projects?per_page=50", c.apiBase, url.PathEscape(accountID))
	body, err := c.get(ctx, target)
	if err != nil {
		return nil, err
	}
	var parsed struct {
		Success bool             `json:"success"`
		Errors  []apiError       `json:"errors"`
		Result  []rawPagesProject `json:"result"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("parse pages response: %w (body: %s)", err, truncForError(body))
	}
	if !parsed.Success {
		return nil, fmt.Errorf("cloudflare pages API: %s", apiErrorString(parsed.Errors))
	}
	out := make([]PagesProject, 0, len(parsed.Result))
	for _, p := range parsed.Result {
		entry := PagesProject{
			Name:             p.Name,
			ID:               p.ID,
			Domains:          p.Domains,
			Subdomain:        p.Subdomain,
			ProductionBranch: p.Source.Config.ProductionBranch,
			CreatedOn:        p.CreatedOn,
		}
		if p.LatestDeployment.ID != "" {
			entry.LatestDeployment = &PagesDeployment{
				ID:           p.LatestDeployment.ID,
				URL:          p.LatestDeployment.URL,
				Environment:  p.LatestDeployment.Environment,
				CreatedOn:    p.LatestDeployment.CreatedOn,
				LatestStage:  p.LatestDeployment.LatestStage.Name,
				LatestStatus: p.LatestDeployment.LatestStage.Status,
			}
		}
		out = append(out, entry)
	}
	return out, nil
}

// Tunnel is one cloudflared tunnel.
type Tunnel struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Status      string `json:"status,omitempty"`
	CreatedAt   string `json:"created_at,omitempty"`
	DeletedAt   string `json:"deleted_at,omitempty"`
	ConnsActive int    `json:"conns_active,omitempty"`
}

// ListTunnels fetches cloudflared tunnels under the given account.
func (c *Client) ListTunnels(ctx context.Context, accountID string) ([]Tunnel, error) {
	if accountID == "" {
		return nil, fmt.Errorf("account_id is required")
	}
	q := url.Values{}
	q.Set("is_deleted", "false")
	q.Set("per_page", "50")
	target := fmt.Sprintf("%s/accounts/%s/cfd_tunnel?%s", c.apiBase, url.PathEscape(accountID), q.Encode())
	body, err := c.get(ctx, target)
	if err != nil {
		return nil, err
	}
	var parsed struct {
		Success bool        `json:"success"`
		Errors  []apiError  `json:"errors"`
		Result  []rawTunnel `json:"result"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("parse tunnels response: %w (body: %s)", err, truncForError(body))
	}
	if !parsed.Success {
		return nil, fmt.Errorf("cloudflare tunnels API: %s", apiErrorString(parsed.Errors))
	}
	out := make([]Tunnel, 0, len(parsed.Result))
	for _, t := range parsed.Result {
		out = append(out, Tunnel{
			ID:          t.ID,
			Name:        t.Name,
			Status:      t.Status,
			CreatedAt:   t.CreatedAt,
			DeletedAt:   t.DeletedAt,
			ConnsActive: len(t.Connections),
		})
	}
	return out, nil
}

// DNSRecord is one row from /zones/{zone_id}/dns_records.
type DNSRecord struct {
	ID         string `json:"id"`
	Type       string `json:"type"`
	Name       string `json:"name"`
	Content    string `json:"content"`
	TTL        int    `json:"ttl"`
	Proxied    bool   `json:"proxied"`
	Locked     bool   `json:"locked,omitempty"`
	ModifiedOn string `json:"modified_on,omitempty"`
}

// ListDNSRecords fetches DNS records for a zone. Optionally filter by record
// type (e.g. "A", "CNAME"). Paginates through results, capped at maxPages
// to avoid pulling tens of thousands of records into memory.
func (c *Client) ListDNSRecords(ctx context.Context, zoneID, recordType string) ([]DNSRecord, error) {
	if zoneID == "" {
		return nil, fmt.Errorf("zone_id is required")
	}
	var out []DNSRecord
	page := 1
	for {
		records, totalPages, err := c.fetchDNSPage(ctx, zoneID, recordType, page)
		if err != nil {
			return nil, err
		}
		out = append(out, records...)
		if page >= totalPages {
			break
		}
		if page >= maxPages {
			return nil, fmt.Errorf("dns_records list exceeded %d pages — refusing to load all %d pages; filter by type or raise maxPages in cloudflare/client.go", maxPages, totalPages)
		}
		page++
	}
	return out, nil
}

func (c *Client) fetchDNSPage(ctx context.Context, zoneID, recordType string, page int) ([]DNSRecord, int, error) {
	q := url.Values{}
	q.Set("page", fmt.Sprintf("%d", page))
	q.Set("per_page", "100")
	if recordType != "" {
		q.Set("type", recordType)
	}
	target := fmt.Sprintf("%s/zones/%s/dns_records?%s", c.apiBase, url.PathEscape(zoneID), q.Encode())
	body, err := c.get(ctx, target)
	if err != nil {
		return nil, 0, err
	}
	var parsed struct {
		Success bool        `json:"success"`
		Errors  []apiError  `json:"errors"`
		Result  []DNSRecord `json:"result"`
		ResultInfo struct {
			TotalPages int `json:"total_pages"`
		} `json:"result_info"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, 0, fmt.Errorf("parse dns_records response: %w (body: %s)", err, truncForError(body))
	}
	if !parsed.Success {
		return nil, 0, fmt.Errorf("cloudflare dns_records API: %s", apiErrorString(parsed.Errors))
	}
	totalPages := parsed.ResultInfo.TotalPages
	if totalPages == 0 {
		totalPages = 1
	}
	return parsed.Result, totalPages, nil
}

// ResolveZoneID looks up a zone by name and returns its ID. Convenience for
// callers who know "styxvanguard.com" but don't want to look up the zone ID.
// Returns the first match if multiple zones share the name (rare).
func (c *Client) ResolveZoneID(ctx context.Context, zoneName string) (string, error) {
	if zoneName == "" {
		return "", fmt.Errorf("zone_name is required")
	}
	q := url.Values{}
	q.Set("name", zoneName)
	target := c.apiBase + "/zones?" + q.Encode()
	body, err := c.get(ctx, target)
	if err != nil {
		return "", err
	}
	var parsed struct {
		Success bool       `json:"success"`
		Errors  []apiError `json:"errors"`
		Result  []rawZone  `json:"result"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return "", fmt.Errorf("parse zones response: %w", err)
	}
	if !parsed.Success {
		return "", fmt.Errorf("cloudflare zones lookup: %s", apiErrorString(parsed.Errors))
	}
	if len(parsed.Result) == 0 {
		return "", fmt.Errorf("no zone matches name %q (the token may not have visibility into it)", zoneName)
	}
	return parsed.Result[0].ID, nil
}

// PagesDeploymentSummary is one entry from a project's deployments list.
// Less detail than the inline LatestDeployment on a PagesProject — this is
// a list view, intentionally compact.
type PagesDeploymentSummary struct {
	ID           string `json:"id"`
	URL          string `json:"url,omitempty"`
	Environment  string `json:"environment,omitempty"`
	CreatedOn    string `json:"created_on,omitempty"`
	LatestStage  string `json:"latest_stage,omitempty"`
	LatestStatus string `json:"latest_status,omitempty"`
}

// ListPagesDeployments fetches recent deployments for a Pages project.
// `limit` caps the list (default 10). Useful for "did the latest deploys
// fail?" without pulling the full deployment history.
func (c *Client) ListPagesDeployments(ctx context.Context, accountID, projectName string, limit int) ([]PagesDeploymentSummary, error) {
	if accountID == "" {
		return nil, fmt.Errorf("account_id is required")
	}
	if projectName == "" {
		return nil, fmt.Errorf("project_name is required")
	}
	if limit <= 0 {
		limit = 10
	}
	q := url.Values{}
	q.Set("per_page", fmt.Sprintf("%d", limit))
	target := fmt.Sprintf("%s/accounts/%s/pages/projects/%s/deployments?%s",
		c.apiBase, url.PathEscape(accountID), url.PathEscape(projectName), q.Encode())
	body, err := c.get(ctx, target)
	if err != nil {
		return nil, err
	}
	var parsed struct {
		Success bool       `json:"success"`
		Errors  []apiError `json:"errors"`
		Result  []struct {
			ID          string `json:"id"`
			URL         string `json:"url"`
			Environment string `json:"environment"`
			CreatedOn   string `json:"created_on"`
			LatestStage struct {
				Name   string `json:"name"`
				Status string `json:"status"`
			} `json:"latest_stage"`
		} `json:"result"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("parse deployments response: %w (body: %s)", err, truncForError(body))
	}
	if !parsed.Success {
		return nil, fmt.Errorf("cloudflare deployments API: %s", apiErrorString(parsed.Errors))
	}
	out := make([]PagesDeploymentSummary, 0, len(parsed.Result))
	for _, d := range parsed.Result {
		out = append(out, PagesDeploymentSummary{
			ID:           d.ID,
			URL:          d.URL,
			Environment:  d.Environment,
			CreatedOn:    d.CreatedOn,
			LatestStage:  d.LatestStage.Name,
			LatestStatus: d.LatestStage.Status,
		})
	}
	return out, nil
}

type rawPagesProject struct {
	Name      string   `json:"name"`
	ID        string   `json:"id"`
	Domains   []string `json:"domains"`
	Subdomain string   `json:"subdomain"`
	CreatedOn string   `json:"created_on"`
	Source    struct {
		Config struct {
			ProductionBranch string `json:"production_branch"`
		} `json:"config"`
	} `json:"source"`
	LatestDeployment struct {
		ID          string `json:"id"`
		URL         string `json:"url"`
		Environment string `json:"environment"`
		CreatedOn   string `json:"created_on"`
		LatestStage struct {
			Name   string `json:"name"`
			Status string `json:"status"`
		} `json:"latest_stage"`
	} `json:"latest_deployment"`
}

type rawTunnel struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Status      string   `json:"status"`
	CreatedAt   string   `json:"created_at"`
	DeletedAt   string   `json:"deleted_at"`
	Connections []rawTunnelConn `json:"connections"`
}

type rawTunnelConn struct {
	ID string `json:"id"`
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
