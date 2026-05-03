// Package homeassistant is a thin client for Home Assistant's REST API.
// We cover the read-only endpoints the homelab-mcp tools need — listing
// entity states, fetching state history. The full HA API (calling services,
// rendering templates, firing events) is out of scope for a read-only
// observability MCP.
//
// Auth uses a Long-Lived Access Token (LLAT) via Bearer header. Generate
// one in HA at /profile → "Long-Lived Access Tokens" → Create.
//
// Credentials are read from environment variables to keep them out of MCP
// tool inputs:
//
//	HOME_ASSISTANT_URL    e.g. http://homeassistant.local:8123 or https://hass.example.com
//	HOME_ASSISTANT_TOKEN  the LLAT
package homeassistant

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

// maxResponseBytes caps every response body we read. HA /api/states on a
// big instance can run a few MB; 50 MB is well past that and stops a
// misconfigured / compromised endpoint from OOM'ing the MCP.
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

// EnvCredentials reads HOME_ASSISTANT_URL/TOKEN from the environment.
// Returns an error naming any missing pieces.
func EnvCredentials() (baseURL, token string, err error) {
	baseURL = strings.TrimSpace(os.Getenv("HOME_ASSISTANT_URL"))
	token = strings.TrimSpace(os.Getenv("HOME_ASSISTANT_TOKEN"))
	missing := []string{}
	if baseURL == "" {
		missing = append(missing, "HOME_ASSISTANT_URL")
	}
	if token == "" {
		missing = append(missing, "HOME_ASSISTANT_TOKEN")
	}
	if len(missing) > 0 {
		return "", "", fmt.Errorf("home assistant integration requires %s in environment — generate a Long-Lived Access Token at /profile in your HA UI",
			strings.Join(missing, ", "))
	}
	return baseURL, token, nil
}

type Client struct {
	baseURL string
	token   string
	http    *http.Client
}

func NewClient(baseURL, token string) (*Client, error) {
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
		baseURL: strings.TrimRight(baseURL, "/"),
		token:   token,
		http:    newHTTPClient(),
	}, nil
}

// newHTTPClient refuses to follow redirects. HA's REST API doesn't issue
// them; a redirect from a user-supplied HA URL could land us on an
// internal-network service we shouldn't be probing.
func newHTTPClient() *http.Client {
	return &http.Client{
		Timeout: 15 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// State is one entity's current state, trimmed to the fields a homelab
// observability MCP usually wants. Skips the bulky `attributes` map by
// default — callers that need attributes can hit the entity directly.
type State struct {
	EntityID    string `json:"entity_id"`
	State       string `json:"state"`
	Domain      string `json:"domain"`           // derived from entity_id prefix
	FriendlyName string `json:"friendly_name,omitempty"` // pulled from attributes
	UnitOfMeasurement string `json:"unit_of_measurement,omitempty"`
	LastChanged string `json:"last_changed,omitempty"`
	LastUpdated string `json:"last_updated,omitempty"`
}

// ListStates fetches all entity states. Optionally filter by domain prefix
// (e.g. "sensor", "binary_sensor", "light", "switch"). Domain matching is
// against the entity_id's prefix before the first dot.
func (c *Client) ListStates(ctx context.Context, domain string) ([]State, error) {
	body, err := c.get(ctx, c.baseURL+"/api/states")
	if err != nil {
		return nil, err
	}
	var raw []rawState
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("parse states response: %w", err)
	}
	out := make([]State, 0, len(raw))
	for _, s := range raw {
		entityDomain := ""
		if i := strings.Index(s.EntityID, "."); i > 0 {
			entityDomain = s.EntityID[:i]
		}
		if domain != "" && entityDomain != domain {
			continue
		}
		state := State{
			EntityID:    s.EntityID,
			State:       s.State,
			Domain:      entityDomain,
			LastChanged: s.LastChanged,
			LastUpdated: s.LastUpdated,
		}
		if name, ok := s.Attributes["friendly_name"].(string); ok {
			state.FriendlyName = name
		}
		if unit, ok := s.Attributes["unit_of_measurement"].(string); ok {
			state.UnitOfMeasurement = unit
		}
		out = append(out, state)
	}
	return out, nil
}

// HistoryPoint is one state snapshot in an entity's history.
type HistoryPoint struct {
	State       string `json:"state"`
	LastChanged string `json:"last_changed,omitempty"`
}

// EntityHistory fetches state changes for an entity over the past `hours`.
// HA's history endpoint returns a nested array (one inner array per
// requested entity); we flatten to a single timeline since the tool always
// asks for one entity at a time.
func (c *Client) EntityHistory(ctx context.Context, entityID string, hours int) ([]HistoryPoint, error) {
	if entityID == "" {
		return nil, fmt.Errorf("entity_id is required")
	}
	if hours <= 0 {
		hours = 24
	}
	start := time.Now().UTC().Add(-time.Duration(hours) * time.Hour).Format("2006-01-02T15:04:05Z")
	target := fmt.Sprintf("%s/api/history/period/%s?filter_entity_id=%s",
		c.baseURL, url.PathEscape(start), url.QueryEscape(entityID))

	body, err := c.get(ctx, target)
	if err != nil {
		return nil, err
	}
	var nested [][]rawHistoryEntry
	if err := json.Unmarshal(body, &nested); err != nil {
		return nil, fmt.Errorf("parse history response: %w", err)
	}
	if len(nested) == 0 {
		return nil, nil
	}
	out := make([]HistoryPoint, 0, len(nested[0]))
	for _, h := range nested[0] {
		out = append(out, HistoryPoint{
			State:       h.State,
			LastChanged: h.LastChanged,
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
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("home assistant request: %w", err)
	}
	defer resp.Body.Close()
	body, err := readCapped(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusUnauthorized {
		return nil, fmt.Errorf("home assistant returned 401 — verify HOME_ASSISTANT_TOKEN is a valid Long-Lived Access Token")
	}
	if resp.StatusCode == http.StatusNotFound {
		return nil, fmt.Errorf("home assistant returned 404 for %s — verify HOME_ASSISTANT_URL points at a running HA instance", target)
	}
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("home assistant HTTP %d: %s", resp.StatusCode, truncForError(body))
	}
	return body, nil
}

type rawState struct {
	EntityID    string                 `json:"entity_id"`
	State       string                 `json:"state"`
	Attributes  map[string]interface{} `json:"attributes"`
	LastChanged string                 `json:"last_changed"`
	LastUpdated string                 `json:"last_updated"`
}

type rawHistoryEntry struct {
	State       string `json:"state"`
	LastChanged string `json:"last_changed"`
}
