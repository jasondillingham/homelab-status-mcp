package tailscale

import (
	"testing"
	"time"
)

// TestMapDevicesClassification — the synthesized Online flag used to be
// hard-coded at 5 minutes which misclassified idle but reachable devices
// as offline. The new contract:
//
//   - LastSeenMinutesAgo is always computed from LastSeen (truth)
//   - Online is true iff LastSeenMinutesAgo is in [0, OnlineThresholdMinutes)
//   - Unparseable LastSeen → LastSeenMinutesAgo = -1, Online = false
//   - Future timestamps (clock skew) clamp to 0, not negative
//
// All branches need coverage so a future revert can't quietly reintroduce
// the original bug.
func TestMapDevicesClassification(t *testing.T) {
	// Fixed `now` so the test isn't time-of-day flaky.
	now := time.Date(2026, 5, 3, 12, 0, 0, 0, time.UTC)
	mkRaw := func(id, lastSeen string) rawDevice {
		return rawDevice{ID: id, Name: id + ".test", LastSeen: lastSeen}
	}
	rfc := func(d time.Duration) string {
		return now.Add(d).Format(time.RFC3339)
	}

	cases := []struct {
		name             string
		lastSeen         string
		wantMinutes      int
		wantOnline       bool
	}{
		{
			name:        "30s ago → 0 min, online",
			lastSeen:    rfc(-30 * time.Second),
			wantMinutes: 0,
			wantOnline:  true,
		},
		{
			name:        "10 min ago → online (5-min threshold misclassified this before)",
			lastSeen:    rfc(-10 * time.Minute),
			wantMinutes: 10,
			wantOnline:  true,
		},
		{
			name:        "14 min ago → still online (just under threshold)",
			lastSeen:    rfc(-14 * time.Minute),
			wantMinutes: 14,
			wantOnline:  true,
		},
		{
			name:        "15 min ago → offline (at threshold boundary)",
			lastSeen:    rfc(-15 * time.Minute),
			wantMinutes: 15,
			wantOnline:  false,
		},
		{
			name:        "30 min ago → offline",
			lastSeen:    rfc(-30 * time.Minute),
			wantMinutes: 30,
			wantOnline:  false,
		},
		{
			name:        "3 days ago → offline",
			lastSeen:    rfc(-72 * time.Hour),
			wantMinutes: 72 * 60,
			wantOnline:  false,
		},
		{
			name:        "future timestamp (clock skew) → clamp to 0, online",
			lastSeen:    rfc(2 * time.Minute),
			wantMinutes: 0,
			wantOnline:  true,
		},
		{
			name:        "empty lastSeen → -1, offline",
			lastSeen:    "",
			wantMinutes: -1,
			wantOnline:  false,
		},
		{
			name:        "garbage lastSeen → -1, offline",
			lastSeen:    "not-a-date",
			wantMinutes: -1,
			wantOnline:  false,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			out := mapDevices([]rawDevice{mkRaw("d1", c.lastSeen)}, now)
			if len(out) != 1 {
				t.Fatalf("expected 1 device, got %d", len(out))
			}
			d := out[0]
			if d.LastSeenMinutesAgo != c.wantMinutes {
				t.Errorf("LastSeenMinutesAgo = %d, want %d", d.LastSeenMinutesAgo, c.wantMinutes)
			}
			if d.Online != c.wantOnline {
				t.Errorf("Online = %v, want %v (minutes=%d, threshold=%d)",
					d.Online, c.wantOnline, d.LastSeenMinutesAgo, OnlineThresholdMinutes)
			}
		})
	}
}

// TestMapDevicesPreservesRawFields — defensive: confirm we don't drop any
// fields when copying rawDevice → Device. A regression here would silently
// hide info the operator expects (e.g. UpdateAvailable, AdvertisedRoutes).
func TestMapDevicesPreservesRawFields(t *testing.T) {
	now := time.Date(2026, 5, 3, 12, 0, 0, 0, time.UTC)
	raw := rawDevice{
		ID:                "node-1",
		Name:              "thor.example.ts.net",
		Hostname:          "thor",
		OS:                "linux",
		Addresses:         []string{"100.64.0.1", "fd7a:115c::1"},
		User:              "jason@",
		LastSeen:          now.Add(-2 * time.Minute).Format(time.RFC3339),
		Authorized:        true,
		IsExternal:        false,
		UpdateAvailable:   true,
		ClientVersion:     "1.62.0",
		AdvertisedRoutes:  []string{"10.0.0.0/24"},
		EnabledRoutes:     []string{"10.0.0.0/24"},
		KeyExpiryDisabled: true,
		Expires:           "2027-01-01T00:00:00Z",
	}
	out := mapDevices([]rawDevice{raw}, now)
	if len(out) != 1 {
		t.Fatalf("expected 1 device, got %d", len(out))
	}
	d := out[0]
	if d.Hostname != raw.Hostname {
		t.Errorf("Hostname dropped: got %q want %q", d.Hostname, raw.Hostname)
	}
	if !d.UpdateAvailable {
		t.Error("UpdateAvailable dropped")
	}
	if len(d.AdvertisedRoutes) != 1 || d.AdvertisedRoutes[0] != "10.0.0.0/24" {
		t.Errorf("AdvertisedRoutes dropped or mangled: %v", d.AdvertisedRoutes)
	}
	if !d.KeyExpiryDisabled {
		t.Error("KeyExpiryDisabled dropped")
	}
	if d.Expires != raw.Expires {
		t.Errorf("Expires dropped: got %q want %q", d.Expires, raw.Expires)
	}
}

// TestOnlineThresholdMinutesExportedConstant — the constant is part of
// the public package surface (the tool surfaces it in responses so callers
// know how Online was computed). Catches an accidental rename or visibility
// flip — both would be silent breaking changes.
func TestOnlineThresholdMinutesExportedConstant(t *testing.T) {
	if OnlineThresholdMinutes <= 0 {
		t.Errorf("OnlineThresholdMinutes must be > 0, got %d", OnlineThresholdMinutes)
	}
	// 15 is the documented value; if it changes, update the package comment too.
	if OnlineThresholdMinutes != 15 {
		t.Errorf("OnlineThresholdMinutes = %d, expected 15. If you intentionally changed it, update the comment in client.go too", OnlineThresholdMinutes)
	}
}
