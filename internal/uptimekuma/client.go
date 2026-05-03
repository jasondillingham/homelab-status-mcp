// Package uptimekuma is a thin client for Uptime Kuma's public status-page
// API. It deliberately covers only the unauthenticated endpoints — the full
// Kuma API requires Socket.IO and credentials, which is out of scope for a
// homelab read-only observability MCP. If your Kuma instance has a status
// page configured, this is enough to answer "what's monitored and which
// monitors are up?" without leaving the conversation.
package uptimekuma

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// maxResponseBytes caps every response body we read. Kuma status-page
// payloads are small JSON; 50 MB is well past anything legitimate and
// stops a misconfigured / compromised endpoint from OOM'ing the MCP.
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

// Monitor is one entry as exposed by a Kuma status page.
type Monitor struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
	Type string `json:"type,omitempty"`
}

// Heartbeat is the latest sample for a monitor (status code + ping ms +
// timestamp). Kuma's status field uses 0=down, 1=up, 2=pending, 3=maintenance.
type Heartbeat struct {
	MonitorID int     `json:"monitor_id"`
	Status    int     `json:"status"`
	StatusStr string  `json:"status_str"`
	PingMs    float64 `json:"ping_ms,omitempty"`
	Time      string  `json:"time,omitempty"`
	Msg       string  `json:"msg,omitempty"`
}

// StatusPage is what GetStatus returns. publicGroupList is flattened into
// a single Monitors slice; the latest heartbeat per monitor is attached.
type StatusPage struct {
	Title         string      `json:"title"`
	Description   string      `json:"description,omitempty"`
	Monitors      []Monitor   `json:"monitors"`
	Heartbeats    []Heartbeat `json:"latest_heartbeats"`
	OverallUp     int         `json:"overall_up"`
	OverallDown   int         `json:"overall_down"`
	OverallTotal  int         `json:"overall_total"`
}

// Client wraps HTTP calls to a Kuma instance's status-page endpoints.
type Client struct {
	baseURL string
	http    *http.Client
}

func NewClient(baseURL string) (*Client, error) {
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
		http:    newHTTPClient(),
	}, nil
}

// newHTTPClient refuses to follow redirects. Kuma's status-page endpoints
// don't redirect; a redirect from a user-supplied Kuma URL could land us
// on an internal-network service we shouldn't probe.
func newHTTPClient() *http.Client {
	return &http.Client{
		Timeout: 10 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// GetStatus fetches a public status page by slug and returns its monitors
// plus the latest heartbeat per monitor. Slug is the segment in the Kuma
// URL after /status/ (e.g. for http://kuma:3001/status/homelab the slug
// is "homelab").
func (c *Client) GetStatus(ctx context.Context, slug string) (*StatusPage, error) {
	if slug == "" {
		return nil, fmt.Errorf("slug is required")
	}

	cfg, err := c.fetchPageConfig(ctx, slug)
	if err != nil {
		return nil, err
	}
	hbs, err := c.fetchHeartbeats(ctx, slug)
	if err != nil {
		return nil, err
	}

	page := &StatusPage{
		Title:       cfg.Config.Title,
		Description: cfg.Config.Description,
	}

	// Flatten publicGroupList into a Monitor slice. Per-monitor Type is
	// captured in the Monitor struct itself; no separate index map needed.
	for _, group := range cfg.PublicGroupList {
		for _, m := range group.MonitorList {
			page.Monitors = append(page.Monitors, Monitor{
				ID:   m.ID,
				Name: m.Name,
				Type: m.Type,
			})
		}
	}

	// Attach latest heartbeat per monitor.
	for monIDStr, beats := range hbs.HeartbeatList {
		if len(beats) == 0 {
			continue
		}
		var monID int
		if _, err := fmt.Sscanf(monIDStr, "%d", &monID); err != nil {
			continue
		}
		latest := beats[len(beats)-1]
		hb := Heartbeat{
			MonitorID: monID,
			Status:    latest.Status,
			StatusStr: statusName(latest.Status),
			PingMs:    latest.Ping,
			Time:      latest.Time,
			Msg:       latest.Msg,
		}
		page.Heartbeats = append(page.Heartbeats, hb)
		page.OverallTotal++
		switch latest.Status {
		case 1:
			page.OverallUp++
		case 0:
			page.OverallDown++
		}
	}

	return page, nil
}

func statusName(s int) string {
	switch s {
	case 0:
		return "down"
	case 1:
		return "up"
	case 2:
		return "pending"
	case 3:
		return "maintenance"
	default:
		return fmt.Sprintf("unknown(%d)", s)
	}
}

type rawPageConfig struct {
	Config struct {
		Title       string `json:"title"`
		Description string `json:"description"`
	} `json:"config"`
	PublicGroupList []struct {
		Name        string `json:"name"`
		MonitorList []struct {
			ID   int    `json:"id"`
			Name string `json:"name"`
			Type string `json:"type"`
		} `json:"monitorList"`
	} `json:"publicGroupList"`
}

type rawHeartbeats struct {
	HeartbeatList map[string][]struct {
		Status int     `json:"status"`
		Ping   float64 `json:"ping"`
		Time   string  `json:"time"`
		Msg    string  `json:"msg"`
	} `json:"heartbeatList"`
}

func (c *Client) fetchPageConfig(ctx context.Context, slug string) (*rawPageConfig, error) {
	target := fmt.Sprintf("%s/api/status-page/%s", c.baseURL, url.PathEscape(slug))
	body, err := c.getJSON(ctx, target)
	if err != nil {
		return nil, fmt.Errorf("fetch status page config: %w", err)
	}
	var cfg rawPageConfig
	if err := json.Unmarshal(body, &cfg); err != nil {
		return nil, fmt.Errorf("parse status page config: %w (body: %s)", err, truncForError(body))
	}
	return &cfg, nil
}

func (c *Client) fetchHeartbeats(ctx context.Context, slug string) (*rawHeartbeats, error) {
	target := fmt.Sprintf("%s/api/status-page/heartbeat/%s", c.baseURL, url.PathEscape(slug))
	body, err := c.getJSON(ctx, target)
	if err != nil {
		return nil, fmt.Errorf("fetch heartbeats: %w", err)
	}
	var hb rawHeartbeats
	if err := json.Unmarshal(body, &hb); err != nil {
		return nil, fmt.Errorf("parse heartbeats: %w (body: %s)", err, truncForError(body))
	}
	return &hb, nil
}

func (c *Client) getJSON(ctx context.Context, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := readCapped(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, truncForError(body))
	}
	return body, nil
}
