package synology

import (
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

func TestPickNetRateEmpty(t *testing.T) {
	if got := pickNetRate(nil, "rx"); got != 0 {
		t.Errorf("nil → %d, want 0", got)
	}
	if got := pickNetRate([]rawNetEntry{}, "tx"); got != 0 {
		t.Errorf("empty → %d, want 0", got)
	}
}
