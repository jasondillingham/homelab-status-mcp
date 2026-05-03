package homeassistant

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestEnvCredentialsAllSet(t *testing.T) {
	t.Setenv("HOME_ASSISTANT_URL", "http://hass.local:8123")
	t.Setenv("HOME_ASSISTANT_TOKEN", "llat-token-here")

	url, tok, err := EnvCredentials()
	if err != nil {
		t.Fatalf("EnvCredentials: %v", err)
	}
	if url != "http://hass.local:8123" || tok != "llat-token-here" {
		t.Errorf("got url=%q token=%q", url, tok)
	}
}

func TestEnvCredentialsTrimsWhitespace(t *testing.T) {
	t.Setenv("HOME_ASSISTANT_URL", "  http://hass.local:8123  ")
	t.Setenv("HOME_ASSISTANT_TOKEN", "  tok  ")
	url, tok, err := EnvCredentials()
	if err != nil {
		t.Fatalf("EnvCredentials: %v", err)
	}
	if url != "http://hass.local:8123" || tok != "tok" {
		t.Errorf("not trimmed: url=%q token=%q", url, tok)
	}
}

func TestEnvCredentialsMissing(t *testing.T) {
	cases := []struct {
		name      string
		url, tok  string
		wantInErr []string
	}{
		{"both missing", "", "", []string{"HOME_ASSISTANT_URL", "HOME_ASSISTANT_TOKEN"}},
		{"only url", "http://hass:8123", "", []string{"HOME_ASSISTANT_TOKEN"}},
		{"only token", "", "tok", []string{"HOME_ASSISTANT_URL"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("HOME_ASSISTANT_URL", c.url)
			t.Setenv("HOME_ASSISTANT_TOKEN", c.tok)
			_, _, err := EnvCredentials()
			if err == nil {
				t.Fatal("expected error")
			}
			for _, want := range c.wantInErr {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("err missing %q: %v", want, err)
				}
			}
		})
	}
}

func TestNewClientValidatesURL(t *testing.T) {
	cases := []struct {
		name    string
		baseURL string
		wantErr bool
	}{
		{"http ok", "http://hass:8123", false},
		{"https ok", "https://hass.example.com", false},
		{"trailing slash trimmed", "http://hass:8123/", false},
		{"ftp rejected", "ftp://hass:8123", true},
		{"no scheme", "hass:8123", true},
		{"empty", "", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := NewClient(c.baseURL, "tok")
			if (err != nil) != c.wantErr {
				t.Errorf("NewClient(%q) err=%v wantErr=%v", c.baseURL, err, c.wantErr)
			}
		})
	}
}

// TestListStatesFiltersByDomain — ListStates accepts an optional domain
// filter (e.g. "sensor", "light"). The filter applies to the entity_id
// prefix before the first dot. A filter of "" returns everything.
func TestListStatesFiltersByDomain(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Verify the Bearer token + Content-Type get sent through.
		if r.Header.Get("Authorization") != "Bearer test-token" {
			t.Errorf("missing/wrong Authorization header: %q", r.Header.Get("Authorization"))
		}
		_, _ = w.Write([]byte(`[
			{"entity_id":"sensor.kitchen_temp","state":"22.5","attributes":{"friendly_name":"Kitchen Temp","unit_of_measurement":"°C"}},
			{"entity_id":"sensor.outdoor_humidity","state":"68","attributes":{"unit_of_measurement":"%"}},
			{"entity_id":"light.kitchen","state":"on","attributes":{"friendly_name":"Kitchen Light"}},
			{"entity_id":"binary_sensor.front_door","state":"off","attributes":{}}
		]`))
	}))
	defer srv.Close()

	c, err := NewClient(srv.URL, "test-token")
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}

	t.Run("no filter returns all", func(t *testing.T) {
		states, err := c.ListStates(context.Background(), "")
		if err != nil {
			t.Fatalf("ListStates: %v", err)
		}
		if len(states) != 4 {
			t.Errorf("expected 4 entities, got %d", len(states))
		}
	})

	t.Run("filter by sensor domain", func(t *testing.T) {
		states, err := c.ListStates(context.Background(), "sensor")
		if err != nil {
			t.Fatalf("ListStates: %v", err)
		}
		if len(states) != 2 {
			t.Errorf("expected 2 sensor entities, got %d (%v)", len(states), entityIDs(states))
		}
		for _, s := range states {
			if s.Domain != "sensor" {
				t.Errorf("entity %q leaked through sensor filter (Domain=%q)", s.EntityID, s.Domain)
			}
		}
	})

	t.Run("filter by light domain", func(t *testing.T) {
		states, err := c.ListStates(context.Background(), "light")
		if err != nil {
			t.Fatalf("ListStates: %v", err)
		}
		if len(states) != 1 || states[0].EntityID != "light.kitchen" {
			t.Errorf("expected only light.kitchen, got %v", entityIDs(states))
		}
		if states[0].FriendlyName != "Kitchen Light" {
			t.Errorf("FriendlyName lost: %q", states[0].FriendlyName)
		}
	})

	t.Run("filter with no matches returns empty", func(t *testing.T) {
		states, err := c.ListStates(context.Background(), "switch")
		if err != nil {
			t.Fatalf("ListStates: %v", err)
		}
		if len(states) != 0 {
			t.Errorf("expected 0 results, got %d", len(states))
		}
	})
}

// TestListStatesPullsAttributesFlat — friendly_name + unit_of_measurement
// are common attributes the tool surfaces at the top level so callers
// don't have to dig into a nested attributes map. Verify the lift works.
func TestListStatesPullsAttributesFlat(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[
			{"entity_id":"sensor.outside","state":"42","attributes":{"friendly_name":"Outside","unit_of_measurement":"°F"}}
		]`))
	}))
	defer srv.Close()

	c, _ := NewClient(srv.URL, "tok")
	states, err := c.ListStates(context.Background(), "")
	if err != nil {
		t.Fatalf("ListStates: %v", err)
	}
	if len(states) != 1 {
		t.Fatalf("expected 1 state, got %d", len(states))
	}
	s := states[0]
	if s.FriendlyName != "Outside" {
		t.Errorf("FriendlyName = %q, want 'Outside'", s.FriendlyName)
	}
	if s.UnitOfMeasurement != "°F" {
		t.Errorf("UnitOfMeasurement = %q, want °F", s.UnitOfMeasurement)
	}
	if s.Domain != "sensor" {
		t.Errorf("Domain = %q, want 'sensor'", s.Domain)
	}
}

// TestListStatesAttributesNonStringDoesNotPanic — friendly_name might come
// back as null, a number, or missing. The current code does a type
// assertion + ok-check, which should be tolerant. Lock that in.
func TestListStatesAttributesNonStringDoesNotPanic(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[
			{"entity_id":"sensor.x","state":"on","attributes":{"friendly_name":null,"unit_of_measurement":42}}
		]`))
	}))
	defer srv.Close()

	c, _ := NewClient(srv.URL, "tok")
	states, err := c.ListStates(context.Background(), "")
	if err != nil {
		t.Fatalf("ListStates panicked or errored: %v", err)
	}
	if len(states) != 1 {
		t.Fatalf("expected 1 state, got %d", len(states))
	}
	if states[0].FriendlyName != "" {
		t.Errorf("non-string friendly_name should produce empty string, got %q", states[0].FriendlyName)
	}
}

// TestEntityHistoryFlattensNestedArray — HA's history endpoint returns a
// nested array shape (one inner array per requested entity). Since we
// always ask for one entity, the tool flattens nested[0] to a single
// timeline.
func TestEntityHistoryFlattensNestedArray(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Confirm the tool builds the expected query (one entity, time bound)
		if !strings.Contains(r.URL.RawQuery, "filter_entity_id=sensor.foo") {
			t.Errorf("missing entity_id filter: %q", r.URL.RawQuery)
		}
		_, _ = w.Write([]byte(`[
			[
				{"state":"on","last_changed":"2026-05-03T10:00:00Z"},
				{"state":"off","last_changed":"2026-05-03T11:00:00Z"},
				{"state":"on","last_changed":"2026-05-03T12:00:00Z"}
			]
		]`))
	}))
	defer srv.Close()

	c, _ := NewClient(srv.URL, "tok")
	hist, err := c.EntityHistory(context.Background(), "sensor.foo", 24)
	if err != nil {
		t.Fatalf("EntityHistory: %v", err)
	}
	if len(hist) != 3 {
		t.Errorf("expected 3 history points, got %d", len(hist))
	}
	if hist[0].State != "on" || hist[2].State != "on" {
		t.Errorf("history not flattened correctly: %+v", hist)
	}
}

// TestEntityHistoryEmptyArray — HA returns [] (empty outer array) when
// the entity has no history. The flatten code must handle that without
// indexing past the slice.
func TestEntityHistoryEmptyArray(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[]`))
	}))
	defer srv.Close()

	c, _ := NewClient(srv.URL, "tok")
	hist, err := c.EntityHistory(context.Background(), "sensor.unknown", 24)
	if err != nil {
		t.Fatalf("EntityHistory: %v", err)
	}
	if len(hist) != 0 {
		t.Errorf("expected empty history, got %d points", len(hist))
	}
}

// TestEntityHistoryRequiresEntityID — caller passes empty entity ID,
// should fast-error rather than hit the API.
func TestEntityHistoryRequiresEntityID(t *testing.T) {
	c, _ := NewClient("http://hass:8123", "tok")
	_, err := c.EntityHistory(context.Background(), "", 24)
	if err == nil {
		t.Fatal("expected error for empty entity_id")
	}
	if !strings.Contains(err.Error(), "entity_id") {
		t.Errorf("error should name entity_id: %v", err)
	}
}

// TestGetMapsHTTPErrorsToHelpfulMessages — 401 should hint at the token
// env var, 404 at the URL env var. Generic 5xx errors include the body
// (truncated) for diagnostics.
func TestGetMapsHTTPErrorsToHelpfulMessages(t *testing.T) {
	cases := []struct {
		name        string
		status      int
		body        string
		wantIn      []string
	}{
		{"401 hints at token", http.StatusUnauthorized, "unauthorized", []string{"HOME_ASSISTANT_TOKEN"}},
		{"404 hints at URL", http.StatusNotFound, "not found", []string{"HOME_ASSISTANT_URL"}},
		{"500 includes body excerpt", http.StatusInternalServerError, "boom", []string{"500", "boom"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(c.status)
				_, _ = w.Write([]byte(c.body))
			}))
			defer srv.Close()

			cli, _ := NewClient(srv.URL, "tok")
			_, err := cli.ListStates(context.Background(), "")
			if err == nil {
				t.Fatal("expected error")
			}
			for _, want := range c.wantIn {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("err missing %q: %v", want, err)
				}
			}
		})
	}
}

// TestRedirectsAreNotFollowed — HA's REST API doesn't redirect; following
// a redirect from a user-supplied URL could land us on an internal-network
// service we shouldn't probe. Verify the client rejects the redirect.
func TestRedirectsAreNotFollowed(t *testing.T) {
	var hits int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		if hits == 1 {
			http.Redirect(w, r, "/api/states-elsewhere", http.StatusFound)
			return
		}
		t.Error("redirect was followed — should not happen")
	}))
	defer srv.Close()

	c, _ := NewClient(srv.URL, "tok")
	_, err := c.ListStates(context.Background(), "")
	if err == nil {
		t.Fatal("expected error since redirect should not be followed and 302 response body isn't valid JSON")
	}
	if hits != 1 {
		t.Errorf("expected exactly 1 request (no redirect follow), got %d", hits)
	}
}

// entityIDs is a tiny helper for clearer test failure messages.
func entityIDs(states []State) []string {
	out := make([]string, len(states))
	for i, s := range states {
		out[i] = s.EntityID
	}
	return out
}

// Confirm that json.NewEncoder usage in test helpers is referenced; the
// import-or-die check by go vet would otherwise complain. (Defensive — if
// a future test adds it as a helper, this stays valid.)
var _ = json.NewEncoder
