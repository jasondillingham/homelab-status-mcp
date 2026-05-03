// Package tailscale wraps the Tailscale REST API
// (https://api.tailscale.com/api/v2). Complements the SSH-based
// tailscale_peers tool by surfacing devices the MCP host can't SSH to —
// phones, ephemeral nodes, NAS appliances, etc — plus per-device subnet
// route approval state.
//
// Auth uses an API access token. Generate one at
// https://login.tailscale.com/admin/settings/keys (choose "API access
// token", not an auth key).
//
// Credentials from environment:
//
//	TAILSCALE_API_TOKEN  the access token (starts with tskey-api-...)
//	TAILSCALE_TAILNET    your tailnet name (e.g. "tail-abc123.ts.net" or org name)
package tailscale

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

const apiBase = "https://api.tailscale.com/api/v2"

// EnvCredentials reads TAILSCALE_API_TOKEN / TAILSCALE_TAILNET from env.
func EnvCredentials() (token, tailnet string, err error) {
	token = strings.TrimSpace(os.Getenv("TAILSCALE_API_TOKEN"))
	tailnet = strings.TrimSpace(os.Getenv("TAILSCALE_TAILNET"))
	missing := []string{}
	if token == "" {
		missing = append(missing, "TAILSCALE_API_TOKEN")
	}
	if tailnet == "" {
		missing = append(missing, "TAILSCALE_TAILNET")
	}
	if len(missing) > 0 {
		return "", "", fmt.Errorf("tailscale integration requires %s in environment — generate an API access token at https://login.tailscale.com/admin/settings/keys",
			strings.Join(missing, ", "))
	}
	return token, tailnet, nil
}

type Client struct {
	token   string
	tailnet string
	http    *http.Client
}

func NewClient(token, tailnet string) *Client {
	return &Client{
		token:   token,
		tailnet: tailnet,
		http:    &http.Client{Timeout: 15 * time.Second},
	}
}

// Device is one entry from /tailnet/{tailnet}/devices.
type Device struct {
	ID                string   `json:"id"`
	Name              string   `json:"name"`
	Hostname          string   `json:"hostname,omitempty"`
	OS                string   `json:"os,omitempty"`
	Addresses         []string `json:"addresses,omitempty"` // tailnet IPs
	User              string   `json:"user,omitempty"`
	LastSeen          string   `json:"last_seen,omitempty"`
	Online            bool     `json:"online"`
	Authorized        bool     `json:"authorized"`
	IsExternal        bool     `json:"is_external,omitempty"`
	UpdateAvailable   bool     `json:"update_available,omitempty"`
	ClientVersion     string   `json:"client_version,omitempty"`
	AdvertisedRoutes  []string `json:"advertised_routes,omitempty"`
	EnabledRoutes     []string `json:"enabled_routes,omitempty"`
	KeyExpiryDisabled bool     `json:"key_expiry_disabled,omitempty"`
	Expires           string   `json:"expires,omitempty"`
}

// ListDevices fetches every device in the tailnet — including the ones the
// MCP host can't SSH to. Useful for "is my phone still on the tailnet?" or
// "which devices are advertising subnet routes?"
func (c *Client) ListDevices(ctx context.Context) ([]Device, error) {
	target := fmt.Sprintf("%s/tailnet/%s/devices", apiBase, url.PathEscape(c.tailnet))
	body, err := c.get(ctx, target)
	if err != nil {
		return nil, err
	}
	var parsed struct {
		Devices []rawDevice `json:"devices"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("parse devices response: %w", err)
	}
	out := make([]Device, 0, len(parsed.Devices))
	now := time.Now().UTC()
	for _, d := range parsed.Devices {
		// "online" isn't a literal API field — derive from lastSeen recency
		// (within the last 5 minutes is a reasonable "online" threshold).
		online := false
		if t, err := time.Parse(time.RFC3339, d.LastSeen); err == nil {
			online = now.Sub(t) < 5*time.Minute
		}
		out = append(out, Device{
			ID:                d.ID,
			Name:              d.Name,
			Hostname:          d.Hostname,
			OS:                d.OS,
			Addresses:         d.Addresses,
			User:              d.User,
			LastSeen:          d.LastSeen,
			Online:            online,
			Authorized:        d.Authorized,
			IsExternal:        d.IsExternal,
			UpdateAvailable:   d.UpdateAvailable,
			ClientVersion:     d.ClientVersion,
			AdvertisedRoutes:  d.AdvertisedRoutes,
			EnabledRoutes:     d.EnabledRoutes,
			KeyExpiryDisabled: d.KeyExpiryDisabled,
			Expires:           d.Expires,
		})
	}
	return out, nil
}

func (c *Client) get(ctx context.Context, target string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", target, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("tailscale request: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusUnauthorized {
		return nil, fmt.Errorf("tailscale returned 401 — verify TAILSCALE_API_TOKEN is a valid API access token (not an auth key)")
	}
	if resp.StatusCode == http.StatusNotFound {
		return nil, fmt.Errorf("tailscale returned 404 — verify TAILSCALE_TAILNET=%q (use the tailnet name from your admin console URL, or '-' for the default)", c.tailnet)
	}
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("tailscale HTTP %d: %s", resp.StatusCode, string(body))
	}
	return body, nil
}

type rawDevice struct {
	ID                string   `json:"id"`
	Name              string   `json:"name"`
	Hostname          string   `json:"hostname"`
	OS                string   `json:"os"`
	Addresses         []string `json:"addresses"`
	User              string   `json:"user"`
	LastSeen          string   `json:"lastSeen"`
	Authorized        bool     `json:"authorized"`
	IsExternal        bool     `json:"isExternal"`
	UpdateAvailable   bool     `json:"updateAvailable"`
	ClientVersion     string   `json:"clientVersion"`
	AdvertisedRoutes  []string `json:"advertisedRoutes"`
	EnabledRoutes     []string `json:"enabledRoutes"`
	KeyExpiryDisabled bool     `json:"keyExpiryDisabled"`
	Expires           string   `json:"expires"`
}
