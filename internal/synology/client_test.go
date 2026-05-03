package synology

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestEnvCredentialsAllSet(t *testing.T) {
	t.Setenv("SYNOLOGY_BASE_URL", "http://nas:5000")
	t.Setenv("SYNOLOGY_USERNAME", "user")
	t.Setenv("SYNOLOGY_PASSWORD", "secret")

	base, user, pass, err := EnvCredentials()
	if err != nil {
		t.Fatalf("EnvCredentials: %v", err)
	}
	if base != "http://nas:5000" || user != "user" || pass != "secret" {
		t.Errorf("got base=%q user=%q pass=%q", base, user, pass)
	}
}

func TestEnvCredentialsMissing(t *testing.T) {
	cases := []struct {
		name      string
		base      string
		user      string
		pass      string
		wantInErr []string
	}{
		{
			name:      "all missing",
			wantInErr: []string{"SYNOLOGY_BASE_URL", "SYNOLOGY_USERNAME", "SYNOLOGY_PASSWORD"},
		},
		{
			name:      "only base set",
			base:      "http://nas:5000",
			wantInErr: []string{"SYNOLOGY_USERNAME", "SYNOLOGY_PASSWORD"},
		},
		{
			name:      "only password missing",
			base:      "http://nas:5000",
			user:      "u",
			wantInErr: []string{"SYNOLOGY_PASSWORD"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("SYNOLOGY_BASE_URL", c.base)
			t.Setenv("SYNOLOGY_USERNAME", c.user)
			t.Setenv("SYNOLOGY_PASSWORD", c.pass)
			_, _, _, err := EnvCredentials()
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
		{"http ok", "http://nas:5000", false},
		{"https ok", "https://nas.example.com", false},
		{"trailing slash trimmed", "http://nas:5000/", false},
		{"ftp rejected", "ftp://nas:5000", true},
		{"no scheme", "nas:5000", true},
		{"empty", "", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := NewClient(c.baseURL, "u", "p")
			if (err != nil) != c.wantErr {
				t.Errorf("NewClient(%q) err=%v, wantErr=%v", c.baseURL, err, c.wantErr)
			}
		})
	}

	// Trailing slash should be trimmed for clean URL composition later.
	c, err := NewClient("http://nas:5000/", "u", "p")
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	if c.baseURL != "http://nas:5000" {
		t.Errorf("baseURL = %q, expected trailing slash trimmed", c.baseURL)
	}
}

func TestPickNetRatePrefersTotal(t *testing.T) {
	// When the device named "total" is present, use it directly. DSM
	// returns this and per-interface entries; "total" is what an operator
	// usually wants.
	nets := []rawNetEntry{
		{Device: "eth0", Rx: 100, Tx: 200},
		{Device: "eth1", Rx: 300, Tx: 400},
		{Device: "total", Rx: 1000, Tx: 2000},
	}
	if got := pickNetRate(nets, "rx"); got != 1000 {
		t.Errorf("rx with total present = %d, want 1000", got)
	}
	if got := pickNetRate(nets, "tx"); got != 2000 {
		t.Errorf("tx with total present = %d, want 2000", got)
	}
}

func TestPickNetRateSumsWhenNoTotal(t *testing.T) {
	// Without a "total" entry, sum the per-interface entries.
	nets := []rawNetEntry{
		{Device: "eth0", Rx: 100, Tx: 200},
		{Device: "eth1", Rx: 300, Tx: 400},
	}
	if got := pickNetRate(nets, "rx"); got != 400 {
		t.Errorf("rx sum = %d, want 400", got)
	}
	if got := pickNetRate(nets, "tx"); got != 600 {
		t.Errorf("tx sum = %d, want 600", got)
	}
}

// TestLoginNeverPutsCredentialsInURL verifies the login call uses POST with
// a form body — credentials must NOT appear in the request URL or query.
// Earlier versions sent passwd= as a URL query parameter, which leaks via
// *url.Error wrapping when http.Client.Do fails (Go's url.Error includes
// the full URL in its Error() string), plus DSM access logs and any
// reverse-proxy access log between the MCP and DSM.
func TestLoginNeverPutsCredentialsInURL(t *testing.T) {
	const (
		username = "test-user"
		password = "super-secret-passwd-do-not-leak"
	)

	var capturedURL, capturedRawQuery, capturedMethod, capturedBody, capturedContentType string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedURL = r.URL.String()
		capturedRawQuery = r.URL.RawQuery
		capturedMethod = r.Method
		capturedContentType = r.Header.Get("Content-Type")
		bodyBytes, _ := io.ReadAll(r.Body)
		capturedBody = string(bodyBytes)
		// Return a syntactically-valid login response so the client doesn't error out.
		_, _ = w.Write([]byte(`{"success":true,"data":{"sid":"FAKESID"}}`))
	}))
	defer srv.Close()

	c, err := NewClient(srv.URL, username, password)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	sid, err := c.login(context.Background())
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	if sid != "FAKESID" {
		t.Errorf("expected FAKESID, got %q", sid)
	}

	if capturedMethod != http.MethodPost {
		t.Errorf("expected POST method, got %q", capturedMethod)
	}
	if capturedRawQuery != "" {
		t.Errorf("URL must have no query — credentials in URL leak via DSM/proxy logs and *url.Error. Got query: %q", capturedRawQuery)
	}
	if strings.Contains(capturedURL, password) {
		t.Errorf("password found in request URL — leak vector. URL: %q", capturedURL)
	}
	if strings.Contains(capturedURL, username) {
		t.Errorf("username found in request URL — leak vector. URL: %q", capturedURL)
	}
	if !strings.Contains(capturedBody, "passwd="+password) {
		t.Errorf("expected password in form body, got body: %q", capturedBody)
	}
	if capturedContentType != "application/x-www-form-urlencoded" {
		t.Errorf("expected x-www-form-urlencoded Content-Type, got %q", capturedContentType)
	}
}

// TestLoadVolumesNeverPutsSIDInURL — same guarantee for the data calls.
// SID is a session credential; keeping it out of the URL keeps it out of
// access logs and *url.Error strings.
func TestLoadVolumesNeverPutsSIDInURL(t *testing.T) {
	var loginHits, dataHits int
	var dataURL, dataRawQuery, dataMethod string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/webapi/auth.cgi":
			loginHits++
			// Return a fake SID for both login and logout.
			_, _ = w.Write([]byte(`{"success":true,"data":{"sid":"FAKESID-99"}}`))
		case "/webapi/entry.cgi":
			dataHits++
			dataURL = r.URL.String()
			dataRawQuery = r.URL.RawQuery
			dataMethod = r.Method
			_, _ = w.Write([]byte(`{"success":true,"data":{"volumes":[]}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c, err := NewClient(srv.URL, "u", "p")
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	if _, err := c.LoadVolumes(context.Background()); err != nil {
		t.Fatalf("LoadVolumes: %v", err)
	}
	if dataHits == 0 {
		t.Fatal("data endpoint was never hit — test plumbing is wrong")
	}
	if dataMethod != http.MethodPost {
		t.Errorf("data call should be POST, got %q", dataMethod)
	}
	if dataRawQuery != "" {
		t.Errorf("data URL must have no query (SID would leak); got query: %q full URL: %q", dataRawQuery, dataURL)
	}
	if strings.Contains(dataURL, "FAKESID-99") {
		t.Errorf("SID found in data URL — leak vector. URL: %q", dataURL)
	}
}

func TestPickNetRateEmpty(t *testing.T) {
	if got := pickNetRate(nil, "rx"); got != 0 {
		t.Errorf("nil → %d, want 0", got)
	}
	if got := pickNetRate([]rawNetEntry{}, "tx"); got != 0 {
		t.Errorf("empty → %d, want 0", got)
	}
}
