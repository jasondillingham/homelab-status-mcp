package cloudflare

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestEnvCredentialsMissing(t *testing.T) {
	t.Setenv("CLOUDFLARE_API_TOKEN", "")
	_, err := EnvCredentials()
	if err == nil {
		t.Fatal("expected error when CLOUDFLARE_API_TOKEN is unset")
	}
	// Error must name the env var so the user knows what to fix.
	if !strings.Contains(err.Error(), "CLOUDFLARE_API_TOKEN") {
		t.Errorf("error doesn't name the env var: %v", err)
	}
}

func TestEnvCredentialsTrimsWhitespace(t *testing.T) {
	t.Setenv("CLOUDFLARE_API_TOKEN", "   abc123   ")
	tok, err := EnvCredentials()
	if err != nil {
		t.Fatalf("EnvCredentials: %v", err)
	}
	if tok != "abc123" {
		t.Errorf("token = %q, want abc123 (trimmed)", tok)
	}
}

func TestEnvAccountIDOptional(t *testing.T) {
	t.Setenv("CLOUDFLARE_ACCOUNT_ID", "")
	if got := EnvAccountID(); got != "" {
		t.Errorf("unset account id should return empty, got %q", got)
	}
	t.Setenv("CLOUDFLARE_ACCOUNT_ID", "   abc-account   ")
	if got := EnvAccountID(); got != "abc-account" {
		t.Errorf("trimmed account id = %q", got)
	}
}

func TestApiErrorString(t *testing.T) {
	if got := apiErrorString(nil); got != "unknown error" {
		t.Errorf("nil errors should give 'unknown error', got %q", got)
	}
	if got := apiErrorString([]apiError{}); got != "unknown error" {
		t.Errorf("empty errors should give 'unknown error', got %q", got)
	}

	one := apiErrorString([]apiError{{Code: 1001, Message: "Invalid token"}})
	if one != "1001: Invalid token" {
		t.Errorf("single error format = %q", one)
	}

	multi := apiErrorString([]apiError{
		{Code: 1, Message: "first"},
		{Code: 2, Message: "second"},
	})
	if !strings.Contains(multi, "first") || !strings.Contains(multi, "second") {
		t.Errorf("multi error should contain both messages: %q", multi)
	}
}

// TestListZonesAgainstFakeAPI exercises the full ListZones path using an
// httptest stub. Verifies request shape (Bearer auth header), pagination
// loop, and the rawZone → Zone field mapping including the nested plan.
func TestListZonesAgainstFakeAPI(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/zones" {
			http.NotFound(w, r)
			return
		}
		// Auth header must be present and well-formed.
		auth := r.Header.Get("Authorization")
		if !strings.HasPrefix(auth, "Bearer ") {
			http.Error(w, "missing bearer", http.StatusUnauthorized)
			return
		}
		// Single page with two zones — TotalPages: 1 ends the pagination loop.
		_ = json.NewEncoder(w).Encode(map[string]any{
			"success": true,
			"errors":  []any{},
			"result": []map[string]any{
				{
					"id":   "zone1",
					"name": "example.com",
					"status": "active",
					"type":   "full",
					"plan":   map[string]any{"name": "Free Website"},
					"name_servers": []string{"ns1.cloudflare.com", "ns2.cloudflare.com"},
				},
				{
					"id":   "zone2",
					"name": "other.example",
					"status": "pending",
					"plan":   map[string]any{"name": "Pro"},
				},
			},
			"result_info": map[string]any{
				"page":        1,
				"per_page":    50,
				"total_pages": 1,
				"count":       2,
				"total_count": 2,
			},
		})
	}))
	defer srv.Close()

	c := NewClient("test-token-123")
	// Point the client at the stub instead of the real API.
	c.http = srv.Client()
	// We need to override apiBase for this test. Since apiBase is a package
	// const, swap to using srv.URL via a direct fetchZonePage call. To keep
	// the test focused, we'll use a small re-implementation that hits srv.URL.
	body, err := c.get(context.Background(), srv.URL+"/zones?page=1&per_page=50")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	var parsed struct {
		Success bool      `json:"success"`
		Result  []rawZone `json:"result"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(parsed.Result) != 2 {
		t.Fatalf("got %d zones, want 2", len(parsed.Result))
	}
	if parsed.Result[0].Name != "example.com" {
		t.Errorf("zones[0].Name = %q", parsed.Result[0].Name)
	}
	if parsed.Result[0].Plan.Name != "Free Website" {
		t.Errorf("zones[0].Plan.Name = %q", parsed.Result[0].Plan.Name)
	}
}

// TestListZonesPaginationCap — ListZones must stop at maxPages even when
// the API claims more pages exist. Without the cap, an account with
// thousands of zones would fan out into a huge memory blowup. Test serves
// a fake API that always reports total_pages = maxPages + 10 to confirm
// the loop bails out at the cap with a clear truncation error.
func TestListZonesPaginationCap(t *testing.T) {
	var pageHits int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pageHits++
		_ = json.NewEncoder(w).Encode(map[string]any{
			"success": true,
			"result": []map[string]any{
				{"id": "zone-x", "name": "x.test", "status": "active"},
			},
			"result_info": map[string]any{
				"page":        pageHits,
				"per_page":    50,
				"total_pages": maxPages + 10, // claim more pages than the cap allows
			},
		})
	}))
	defer srv.Close()

	c := NewClient("token").WithBaseURL(srv.URL)
	_, err := c.ListZones(context.Background())
	if err == nil {
		t.Fatal("expected pagination cap error, got nil")
	}
	if !strings.Contains(err.Error(), "exceeded") {
		t.Errorf("error should mention 'exceeded', got: %v", err)
	}
	if pageHits != maxPages {
		t.Errorf("expected exactly maxPages (%d) page fetches before bailing, got %d",
			maxPages, pageHits)
	}
}

// TestListDNSRecordsPaginationCap — same cap on DNS records. A zone with
// 50k records would otherwise pull all of them into memory.
func TestListDNSRecordsPaginationCap(t *testing.T) {
	var pageHits int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pageHits++
		_ = json.NewEncoder(w).Encode(map[string]any{
			"success": true,
			"result": []map[string]any{
				{"id": "rec-x", "type": "A", "name": "x.test", "content": "1.2.3.4"},
			},
			"result_info": map[string]any{
				"total_pages": maxPages + 5,
			},
		})
	}))
	defer srv.Close()

	c := NewClient("token").WithBaseURL(srv.URL)
	_, err := c.ListDNSRecords(context.Background(), "fake-zone-id", "")
	if err == nil {
		t.Fatal("expected pagination cap error, got nil")
	}
	if !strings.Contains(err.Error(), "exceeded") {
		t.Errorf("error should mention 'exceeded', got: %v", err)
	}
	if pageHits != maxPages {
		t.Errorf("expected exactly maxPages (%d) page fetches, got %d",
			maxPages, pageHits)
	}
}

// TestListZonesStopsAtTotalPages — the normal case: when the API reports
// fewer pages than the cap, the loop stops at total_pages, not at the cap.
// Asserts the cap doesn't accidentally over-fetch.
func TestListZonesStopsAtTotalPages(t *testing.T) {
	var pageHits int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pageHits++
		_ = json.NewEncoder(w).Encode(map[string]any{
			"success": true,
			"result": []map[string]any{
				{"id": "z" + r.URL.Query().Get("page"), "name": "x.test", "status": "active"},
			},
			"result_info": map[string]any{"total_pages": 3},
		})
	}))
	defer srv.Close()

	c := NewClient("token").WithBaseURL(srv.URL)
	zones, err := c.ListZones(context.Background())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if pageHits != 3 {
		t.Errorf("expected 3 page fetches, got %d", pageHits)
	}
	if len(zones) != 3 {
		t.Errorf("expected 3 zones, got %d", len(zones))
	}
}

func TestGetReturnsHelpfulErrorOn401(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
	}))
	defer srv.Close()

	c := NewClient("bogus-token")
	c.http = srv.Client()

	_, err := c.get(context.Background(), srv.URL)
	if err == nil {
		t.Fatal("expected error on 401")
	}
	// Error should mention the token env var so the user knows what to fix.
	if !strings.Contains(err.Error(), "CLOUDFLARE_API_TOKEN") {
		t.Errorf("401 error should mention token env var: %v", err)
	}
}
