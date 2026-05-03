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

// maxResponseBytes caps every response body we read. Tailscale device list
// is small JSON (KB, not MB); cap protects against a misconfigured /
// compromised endpoint trying to OOM the MCP.
const maxResponseBytes = 50 << 20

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

const errBodyMax = 512

func truncForError(b []byte) string {
	if len(b) <= errBodyMax {
		return string(b)
	}
	return string(b[:errBodyMax]) + "...[truncated]"
}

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
		http:    newHTTPClient(),
	}
}

// newHTTPClient refuses to follow redirects. Tailscale's API doesn't
// redirect; blocking the follow removes any ambiguity about what we're
// talking to and stops a hijacked DNS / TLS path from steering us
// elsewhere.
func newHTTPClient() *http.Client {
	return &http.Client{
		Timeout: 15 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// OnlineThresholdMinutes is how recently a device's lastSeen must be to
// flag Online=true. Tailscale's API has no authoritative "online" field —
// we synthesize it from lastSeen recency. 15 minutes is a balance:
//   - Idle laptops on Wi-Fi may not refresh lastSeen on every keepalive,
//     so a 5-minute threshold misclassified them as offline.
//   - 15 minutes still catches genuinely-offline devices (a truly
//     unreachable device's lastSeen rapidly grows past this).
//
// Tools surface this constant so callers know how Online was computed and
// can apply their own threshold against LastSeenMinutesAgo if 15m is wrong
// for their use case.
const OnlineThresholdMinutes = 15

// Device is one entry from /tailnet/{tailnet}/devices.
type Device struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Hostname string   `json:"hostname,omitempty"`
	OS       string   `json:"os,omitempty"`
	Addresses []string `json:"addresses,omitempty"` // tailnet IPs
	User     string   `json:"user,omitempty"`
	LastSeen string   `json:"last_seen,omitempty"`
	// LastSeenMinutesAgo is computed from LastSeen at fetch time. -1 when
	// LastSeen is missing or unparseable. The raw number; callers that
	// dislike the OnlineThresholdMinutes default can apply their own.
	LastSeenMinutesAgo int  `json:"last_seen_minutes_ago"`
	Online             bool `json:"online"` // LastSeenMinutesAgo >= 0 && < OnlineThresholdMinutes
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
	return mapDevices(parsed.Devices, time.Now().UTC()), nil
}

// mapDevices converts raw API devices into the MCP-facing Device shape and
// computes LastSeenMinutesAgo / Online from the lastSeen timestamp.
// Extracted from ListDevices so tests can exercise the classification
// logic directly without faking the HTTP transport.
//
// `now` is passed in (rather than read inside) so tests can pin time and
// avoid flakiness — production callers always pass time.Now().UTC().
func mapDevices(raw []rawDevice, now time.Time) []Device {
	out := make([]Device, 0, len(raw))
	for _, d := range raw {
		minutesAgo := -1
		if t, err := time.Parse(time.RFC3339, d.LastSeen); err == nil {
			delta := now.Sub(t)
			if delta < 0 {
				// Clock skew between us and Tailscale's API: clamp to 0
				// rather than report a negative "minutes ago."
				delta = 0
			}
			minutesAgo = int(delta.Minutes())
		}
		online := minutesAgo >= 0 && minutesAgo < OnlineThresholdMinutes
		out = append(out, Device{
			ID:                 d.ID,
			Name:               d.Name,
			Hostname:           d.Hostname,
			OS:                 d.OS,
			Addresses:          d.Addresses,
			User:               d.User,
			LastSeen:           d.LastSeen,
			LastSeenMinutesAgo: minutesAgo,
			Online:             online,
			Authorized:         d.Authorized,
			IsExternal:         d.IsExternal,
			UpdateAvailable:    d.UpdateAvailable,
			ClientVersion:      d.ClientVersion,
			AdvertisedRoutes:   d.AdvertisedRoutes,
			EnabledRoutes:      d.EnabledRoutes,
			KeyExpiryDisabled:  d.KeyExpiryDisabled,
			Expires:            d.Expires,
		})
	}
	return out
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
	body, err := readCapped(resp.Body)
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
		return nil, fmt.Errorf("tailscale HTTP %d: %s", resp.StatusCode, truncForError(body))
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
