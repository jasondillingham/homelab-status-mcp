package uptimekuma

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestNewClientValidatesURL(t *testing.T) {
	cases := []struct {
		name    string
		baseURL string
		wantErr bool
	}{
		{"http ok", "http://kuma:3001", false},
		{"https ok", "https://kuma.example.com", false},
		{"trailing slash trimmed", "http://kuma:3001/", false},
		{"ftp rejected", "ftp://kuma", true},
		{"no scheme", "kuma:3001", true},
		{"empty", "", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := NewClient(c.baseURL)
			if (err != nil) != c.wantErr {
				t.Errorf("NewClient(%q) err=%v, wantErr=%v", c.baseURL, err, c.wantErr)
			}
		})
	}

	c, err := NewClient("http://kuma:3001/")
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	if c.baseURL != "http://kuma:3001" {
		t.Errorf("trailing slash should be trimmed: got %q", c.baseURL)
	}
}

func TestStatusName(t *testing.T) {
	cases := map[int]string{
		0: "down",
		1: "up",
		2: "pending",
		3: "maintenance",
	}
	for code, want := range cases {
		if got := statusName(code); got != want {
			t.Errorf("statusName(%d) = %q, want %q", code, got, want)
		}
	}
	// Unknown codes should produce a labeled fallback rather than silently
	// returning "down" or empty.
	if got := statusName(99); !strings.Contains(got, "99") {
		t.Errorf("statusName(99) should mention the code: got %q", got)
	}
}

// TestGetStatusHappyPath exercises the full GetStatus flow against an
// httptest stub: fetches /api/status-page/<slug> for config and
// /api/status-page/heartbeat/<slug> for monitor heartbeats, joins them,
// computes the up/down/total summary.
func TestGetStatusHappyPath(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/api/status-page/homelab"):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"config": map[string]any{
					"title":       "Homelab Status",
					"description": "What's up at home",
				},
				"publicGroupList": []map[string]any{
					{
						"name": "Internal",
						"monitorList": []map[string]any{
							{"id": 1, "name": "Plex", "type": "http"},
							{"id": 2, "name": "NAS", "type": "ping"},
						},
					},
				},
			})
		case strings.HasSuffix(r.URL.Path, "/api/status-page/heartbeat/homelab"):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"heartbeatList": map[string][]map[string]any{
					"1": {{"status": 1, "ping": 12.5, "time": "2026-05-03T14:00:00Z"}},
					"2": {{"status": 0, "ping": 0.0, "time": "2026-05-03T14:00:00Z", "msg": "timeout"}},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c, err := NewClient(srv.URL)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	page, err := c.GetStatus(context.Background(), "homelab")
	if err != nil {
		t.Fatalf("GetStatus: %v", err)
	}

	if page.Title != "Homelab Status" {
		t.Errorf("Title = %q", page.Title)
	}
	if len(page.Monitors) != 2 {
		t.Fatalf("got %d monitors, want 2", len(page.Monitors))
	}
	if page.Monitors[0].Name != "Plex" {
		t.Errorf("monitor[0].Name = %q", page.Monitors[0].Name)
	}
	if page.OverallUp != 1 {
		t.Errorf("OverallUp = %d, want 1 (Plex was status=1)", page.OverallUp)
	}
	if page.OverallDown != 1 {
		t.Errorf("OverallDown = %d, want 1 (NAS was status=0)", page.OverallDown)
	}
	if page.OverallTotal != 2 {
		t.Errorf("OverallTotal = %d, want 2", page.OverallTotal)
	}

	// Heartbeats include the StatusStr human label and the Msg from the
	// down entry, so the response is self-describing.
	statusByID := map[int]Heartbeat{}
	for _, hb := range page.Heartbeats {
		statusByID[hb.MonitorID] = hb
	}
	if statusByID[1].StatusStr != "up" {
		t.Errorf("monitor 1 status_str = %q", statusByID[1].StatusStr)
	}
	if statusByID[2].StatusStr != "down" {
		t.Errorf("monitor 2 status_str = %q", statusByID[2].StatusStr)
	}
	if statusByID[2].Msg != "timeout" {
		t.Errorf("monitor 2 msg = %q", statusByID[2].Msg)
	}
}

func TestGetStatusRequiresSlug(t *testing.T) {
	c, err := NewClient("http://kuma:3001")
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	if _, err := c.GetStatus(context.Background(), ""); err == nil {
		t.Error("empty slug should error")
	}
}

func TestGetStatus404Surfaces(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	defer srv.Close()

	c, err := NewClient(srv.URL)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	_, err = c.GetStatus(context.Background(), "nonexistent")
	if err == nil {
		t.Error("404 should surface an error")
	}
}
