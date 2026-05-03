// Package synology is a thin client for Synology DSM's Web API. Auth uses
// username/password against /webapi/auth.cgi to acquire a session ID, which
// is then passed as `_sid` on subsequent calls. We deliberately keep the
// client small — just enough surface to power the read-only homelab-mcp
// tools (volume health, system info). DSM has dozens more endpoints; we
// add them as MCP tools demand.
//
// Credentials are read from environment variables to keep them out of MCP
// tool inputs (which would otherwise log to the conversation):
//
//	SYNOLOGY_BASE_URL  e.g. http://10.0.0.10:5000 or https://nas:5001
//	SYNOLOGY_USERNAME
//	SYNOLOGY_PASSWORD
//
// Per-call BaseURL overrides are allowed; per-call passwords are not, since
// they'd land in the conversation transcript.
package synology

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

// EnvCredentials reads SYNOLOGY_BASE_URL/USERNAME/PASSWORD from the
// environment. Returns an error if any of the three is missing — callers
// should pass that error straight through to the user so they know exactly
// which env var to set.
func EnvCredentials() (baseURL, username, password string, err error) {
	baseURL = os.Getenv("SYNOLOGY_BASE_URL")
	username = os.Getenv("SYNOLOGY_USERNAME")
	password = os.Getenv("SYNOLOGY_PASSWORD")
	missing := []string{}
	if baseURL == "" {
		missing = append(missing, "SYNOLOGY_BASE_URL")
	}
	if username == "" {
		missing = append(missing, "SYNOLOGY_USERNAME")
	}
	if password == "" {
		missing = append(missing, "SYNOLOGY_PASSWORD")
	}
	if len(missing) > 0 {
		return "", "", "", fmt.Errorf("synology integration requires %s in environment — set them where the MCP server runs",
			strings.Join(missing, ", "))
	}
	return baseURL, username, password, nil
}

type Client struct {
	baseURL  string
	username string
	password string
	http     *http.Client
}

// NewClient returns a Client. baseURL must be the DSM root (e.g.
// http://nas:5000). The username/password pair is held in memory for the
// life of the client to support refresh-on-401, but never logged.
func NewClient(baseURL, username, password string) (*Client, error) {
	u, err := url.Parse(baseURL)
	if err != nil {
		return nil, fmt.Errorf("invalid base URL: %w", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, fmt.Errorf("base URL must be http or https (got %q)", u.Scheme)
	}
	if u.Host == "" {
		return nil, fmt.Errorf("base URL is missing a host")
	}
	return &Client{
		baseURL:  strings.TrimRight(baseURL, "/"),
		username: username,
		password: password,
		http:     &http.Client{Timeout: 15 * time.Second},
	}, nil
}

// login authenticates against /webapi/auth.cgi and returns the session ID
// (sid). Sessions on DSM expire after some time; callers that hit a
// session-invalidated error should call login again. We don't auto-refresh
// because all our reads are one-shot.
func (c *Client) login(ctx context.Context) (string, error) {
	q := url.Values{}
	q.Set("api", "SYNO.API.Auth")
	q.Set("version", "3")
	q.Set("method", "login")
	q.Set("account", c.username)
	q.Set("passwd", c.password)
	q.Set("session", "homelab-mcp")
	q.Set("format", "sid")

	target := c.baseURL + "/webapi/auth.cgi?" + q.Encode()
	req, err := http.NewRequestWithContext(ctx, "GET", target, nil)
	if err != nil {
		return "", err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return "", fmt.Errorf("synology login: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", err
	}

	var parsed struct {
		Data struct {
			SID string `json:"sid"`
		} `json:"data"`
		Success bool `json:"success"`
		Error   struct {
			Code int `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return "", fmt.Errorf("parse login response: %w (body: %s)", err, string(body))
	}
	if !parsed.Success {
		return "", fmt.Errorf("synology login failed (DSM error code %d) — verify SYNOLOGY_USERNAME/PASSWORD; the user may need 'Web API' permission",
			parsed.Error.Code)
	}
	if parsed.Data.SID == "" {
		return "", fmt.Errorf("synology login returned empty sid (body: %s)", string(body))
	}
	return parsed.Data.SID, nil
}

// logout invalidates the session. Best-effort — we ignore errors since the
// session expires on its own and a stale session is harmless.
func (c *Client) logout(ctx context.Context, sid string) {
	q := url.Values{}
	q.Set("api", "SYNO.API.Auth")
	q.Set("version", "1")
	q.Set("method", "logout")
	q.Set("session", "homelab-mcp")
	q.Set("_sid", sid)
	target := c.baseURL + "/webapi/auth.cgi?" + q.Encode()
	req, err := http.NewRequestWithContext(ctx, "GET", target, nil)
	if err != nil {
		return
	}
	resp, _ := c.http.Do(req)
	if resp != nil {
		resp.Body.Close()
	}
}

// Volume is the shape of one volume entry from SYNO.Storage.CGI.Storage.
type Volume struct {
	ID          string  `json:"id"`
	Status      string  `json:"status"`
	FSType      string  `json:"fs_type,omitempty"`
	SizeTotalGB float64 `json:"size_total_gb"`
	SizeUsedGB  float64 `json:"size_used_gb"`
	SizeFreeGB  float64 `json:"size_free_gb"`
	UsedPercent float64 `json:"used_percent"`
	RAIDType    string  `json:"raid_type,omitempty"`
	NumDisks    int     `json:"num_disks,omitempty"`
}

// LoadVolumes fetches volume info for the configured DSM. Logs in, calls
// SYNO.Storage.CGI.Storage.load_info, parses the volume list, logs out.
func (c *Client) LoadVolumes(ctx context.Context) ([]Volume, error) {
	sid, err := c.login(ctx)
	if err != nil {
		return nil, err
	}
	defer c.logout(ctx, sid)

	q := url.Values{}
	q.Set("api", "SYNO.Storage.CGI.Storage")
	q.Set("version", "1")
	q.Set("method", "load_info")
	q.Set("_sid", sid)
	target := c.baseURL + "/webapi/entry.cgi?" + q.Encode()

	req, err := http.NewRequestWithContext(ctx, "GET", target, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("synology storage call: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("synology storage returned HTTP %d: %s", resp.StatusCode, string(body))
	}

	var parsed struct {
		Data struct {
			Volumes []rawVolume `json:"volumes"`
		} `json:"data"`
		Success bool `json:"success"`
		Error   struct {
			Code int `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("parse storage response: %w (body: %s)", err, string(body))
	}
	if !parsed.Success {
		return nil, fmt.Errorf("synology storage call failed (DSM error code %d)", parsed.Error.Code)
	}

	out := make([]Volume, 0, len(parsed.Data.Volumes))
	for _, v := range parsed.Data.Volumes {
		var totalBytes, usedBytes int64
		if v.Size.Total != "" {
			fmt.Sscanf(v.Size.Total, "%d", &totalBytes)
		}
		if v.Size.Used != "" {
			fmt.Sscanf(v.Size.Used, "%d", &usedBytes)
		}
		totalGB := float64(totalBytes) / (1024 * 1024 * 1024)
		usedGB := float64(usedBytes) / (1024 * 1024 * 1024)
		freeGB := totalGB - usedGB
		var pct float64
		if totalBytes > 0 {
			pct = float64(usedBytes) / float64(totalBytes) * 100
		}
		out = append(out, Volume{
			ID:          v.ID,
			Status:      v.Status,
			FSType:      v.FSType,
			SizeTotalGB: totalGB,
			SizeUsedGB:  usedGB,
			SizeFreeGB:  freeGB,
			UsedPercent: pct,
			RAIDType:    v.RAIDType,
			NumDisks:    v.NumDisks,
		})
	}
	return out, nil
}

// rawVolume mirrors DSM's wire format. Sizes are returned as strings of
// bytes (DSM API quirk — int64 in JSON would be more obvious but the API
// historically used strings to dodge JS precision issues).
type rawVolume struct {
	ID       string `json:"id"`
	Status   string `json:"status"`
	FSType   string `json:"fs_type"`
	RAIDType string `json:"raid_type"`
	NumDisks int    `json:"num_disks"`
	Size     struct {
		Total string `json:"total"`
		Used  string `json:"used"`
	} `json:"size"`
}
