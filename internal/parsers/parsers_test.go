package parsers

import (
	"os"
	"path/filepath"
	"testing"
)

// fixture loads a testdata/ file. Fails the test if the file is missing —
// missing fixtures usually mean a rename without a corresponding rename here.
func fixture(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatalf("load fixture %q: %v", name, err)
	}
	return string(data)
}

func TestLoadAvg(t *testing.T) {
	a, b, c, ok := LoadAvg(fixture(t, "uptime_typical.txt"))
	if !ok {
		t.Fatal("LoadAvg returned ok=false on a well-formed input")
	}
	if a != 7.30 || b != 6.95 || c != 3.73 {
		t.Errorf("LoadAvg = (%v, %v, %v), want (7.30, 6.95, 3.73)", a, b, c)
	}

	if _, _, _, ok := LoadAvg("garbage with no load average"); ok {
		t.Error("LoadAvg returned ok=true on input without 'load average:'")
	}
}

func TestFreeBytes(t *testing.T) {
	total, used, free := FreeBytes(fixture(t, "free_b_typical.txt"))
	if total != 33492738048 {
		t.Errorf("total = %d, want 33492738048", total)
	}
	if used != 2291404800 {
		t.Errorf("used = %d, want 2291404800", used)
	}
	if free != 18312130560 {
		t.Errorf("free = %d, want 18312130560", free)
	}
}

func TestDiskUsage(t *testing.T) {
	mounts := DiskUsage(fixture(t, "df_pb1_typical.txt"))

	// tmpfs / devtmpfs / overlay should all be filtered out.
	for _, m := range mounts {
		switch {
		case m.MountedOn == "/dev/shm",
			m.MountedOn == "/dev",
			m.Filesystem == "overlay":
			t.Errorf("DiskUsage included pseudo-fs entry %+v", m)
		}
	}

	want := map[string]int64{
		"/":         982240026624,
		"/boot/efi": 1124999168,
		"/mnt/nas":  21474836480000,
	}
	got := map[string]int64{}
	for _, m := range mounts {
		got[m.MountedOn] = m.Total
	}
	for mp, total := range want {
		if got[mp] != total {
			t.Errorf("mount %s total = %d, want %d", mp, got[mp], total)
		}
	}
}

func TestDockerPS(t *testing.T) {
	containers := DockerPS(fixture(t, "docker_ps_json_typical.txt"))
	if len(containers) != 2 {
		t.Fatalf("got %d containers, want 2", len(containers))
	}
	if containers[0].Names != "nginx-test" || containers[0].Image != "nginx:latest" {
		t.Errorf("container[0] = %+v", containers[0])
	}
	if containers[1].Names != "paperless" || containers[1].State != "running" {
		t.Errorf("container[1] = %+v", containers[1])
	}

	// Malformed JSON lines should be silently skipped (graceful degradation
	// when Docker output format drifts), not panic.
	mixed := containers[0].Names + "\n{not valid json\n" + `{"ID":"x","Names":"third","Image":"alpine","Status":"Up","State":"running","Ports":""}`
	out := DockerPS(mixed)
	// Whatever the count, the call must not panic and must return the valid lines.
	if len(out) == 0 {
		t.Error("DockerPS dropped a valid JSON line when mixed with garbage")
	}
}

func TestWGShow(t *testing.T) {
	interfaces := WGShow(fixture(t, "wg_show_basic.txt"))
	if len(interfaces) != 1 {
		t.Fatalf("got %d interfaces, want 1", len(interfaces))
	}
	iface := interfaces[0]
	if iface.Name != "wg0" {
		t.Errorf("interface name = %q, want wg0", iface.Name)
	}
	if iface.ListeningPort != 51820 {
		t.Errorf("listening_port = %d, want 51820", iface.ListeningPort)
	}
	if iface.PublicKey != "AbCdEfGhIjKlMnOpQrStUvWxYz0123456789ABCDEF=" {
		t.Errorf("public_key = %q, mismatch", iface.PublicKey)
	}
	if len(iface.Peers) != 2 {
		t.Fatalf("got %d peers, want 2", len(iface.Peers))
	}
	if iface.Peers[0].Endpoint != "192.0.2.10:51820" {
		t.Errorf("peer[0].endpoint = %q", iface.Peers[0].Endpoint)
	}
	if iface.Peers[0].KeepaliveSec != 25 {
		t.Errorf("peer[0].keepalive_sec = %d, want 25", iface.Peers[0].KeepaliveSec)
	}
	if iface.Peers[1].AllowedIPs != "10.0.0.3/32, 10.0.0.4/32" {
		t.Errorf("peer[1].allowed_ips = %q", iface.Peers[1].AllowedIPs)
	}
	// peer[1] has no persistent keepalive line — should default to 0 (zero value).
	if iface.Peers[1].KeepaliveSec != 0 {
		t.Errorf("peer[1].keepalive_sec = %d, want 0 (no persistent keepalive line)", iface.Peers[1].KeepaliveSec)
	}

	// Empty input should not panic.
	if got := WGShow(""); len(got) != 0 {
		t.Errorf("WGShow(\"\") = %v, want empty", got)
	}
}
