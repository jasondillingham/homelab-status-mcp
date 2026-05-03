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

func TestAptUpdates(t *testing.T) {
	updates := AptUpdates(fixture(t, "apt_upgradable_typical.txt"))
	if len(updates) != 5 {
		t.Fatalf("got %d updates, want 5", len(updates))
	}

	// curl is a security update — should be flagged
	curl := updates[0]
	if curl.Package != "curl" {
		t.Errorf("updates[0].Package = %q", curl.Package)
	}
	if !curl.IsSecurity {
		t.Error("curl from jammy-security should be flagged is_security=true")
	}
	if curl.NewVersion != "7.81.0-1ubuntu1.20" {
		t.Errorf("curl new version = %q", curl.NewVersion)
	}
	if curl.CurrentVersion != "7.81.0-1ubuntu1.18" {
		t.Errorf("curl current version = %q", curl.CurrentVersion)
	}

	// docker-ce is from jammy (no security suffix) — not a security update
	docker := updates[1]
	if docker.Package != "docker-ce" {
		t.Errorf("updates[1].Package = %q", docker.Package)
	}
	if docker.IsSecurity {
		t.Error("docker-ce from jammy should NOT be flagged is_security")
	}

	// Empty input + Listing... header should yield empty
	if got := AptUpdates("Listing... Done\n"); len(got) != 0 {
		t.Errorf("only-header input returned %d updates", len(got))
	}
}

func TestZFSPools(t *testing.T) {
	pools := ZFSPools(fixture(t, "zpool_status_typical.txt"))
	if len(pools) != 2 {
		t.Fatalf("got %d pools, want 2", len(pools))
	}

	tank := pools[0]
	if tank.Name != "tank" {
		t.Errorf("pools[0].Name = %q", tank.Name)
	}
	if tank.State != "ONLINE" {
		t.Errorf("tank state = %q, want ONLINE", tank.State)
	}
	// 4 vdevs: tank, mirror-0, sda, sdb
	if len(tank.Vdevs) != 4 {
		t.Errorf("tank vdev count = %d, want 4", len(tank.Vdevs))
	}

	backup := pools[1]
	if backup.State != "DEGRADED" {
		t.Errorf("backup state = %q, want DEGRADED", backup.State)
	}
	// One of the vdevs should be OFFLINE
	foundOffline := false
	for _, v := range backup.Vdevs {
		if v.State == "OFFLINE" {
			foundOffline = true
		}
	}
	if !foundOffline {
		t.Error("expected an OFFLINE vdev in the backup pool")
	}

	// Empty input is well-behaved
	if got := ZFSPools(""); len(got) != 0 {
		t.Errorf("empty input: got %v", got)
	}
}

func TestMountPoints(t *testing.T) {
	mounts := MountPoints(fixture(t, "mount_typical.txt"))
	if len(mounts) != 8 {
		t.Fatalf("got %d mounts, want 8", len(mounts))
	}

	byTarget := map[string]MountPoint{}
	for _, m := range mounts {
		byTarget[m.Target] = m
	}

	root := byTarget["/"]
	if root.Source != "/dev/nvme0n1p2" {
		t.Errorf("/ source = %q", root.Source)
	}
	if root.FSType != "ext4" {
		t.Errorf("/ fstype = %q", root.FSType)
	}
	if root.IsReadOnly {
		t.Error("/ should not be read-only (rw in options)")
	}
	if root.IsRemote {
		t.Error("/ should not be remote (ext4)")
	}

	nas := byTarget["/mnt/nas"]
	if !nas.IsRemote {
		t.Error("nfs4 mount should be flagged remote")
	}
	if nas.FSType != "nfs4" {
		t.Errorf("nas fstype = %q", nas.FSType)
	}

	media := byTarget["/mnt/media"]
	if !media.IsRemote {
		t.Error("cifs mount should be flagged remote")
	}

	usb := byTarget["/mnt/usb"]
	if !usb.IsReadOnly {
		t.Error("/mnt/usb has 'ro' in options, should be flagged read-only")
	}

	if got := MountPoints(""); len(got) != 0 {
		t.Errorf("empty input: got %v", got)
	}

	// Empty parens are valid (filesystem reports no mount options) — the
	// row should be kept with an empty Options slice, not dropped.
	emptyParens := `/dev/sda1 on /mnt/x type ext4 ()
/dev/sda2 on /mnt/y type ext4 (rw,relatime)`
	out := MountPoints(emptyParens)
	if len(out) != 2 {
		t.Errorf("both rows should parse: got %d, want 2", len(out))
	}
	if len(out) >= 1 && len(out[0].Options) != 0 {
		t.Errorf("empty parens row should have empty Options, got %v", out[0].Options)
	}
	if len(out) >= 2 && len(out[1].Options) != 2 {
		t.Errorf("rw,relatime row should have 2 options, got %v", out[1].Options)
	}
}

func TestFailedUnits(t *testing.T) {
	units := FailedUnits(fixture(t, "systemctl_failed_typical.txt"))
	if len(units) != 3 {
		t.Fatalf("got %d units, want 3", len(units))
	}

	if units[0].Unit != "fwupd-refresh.service" {
		t.Errorf("units[0].Unit = %q", units[0].Unit)
	}
	if units[0].Load != "loaded" {
		t.Errorf("units[0].Load = %q", units[0].Load)
	}
	if units[0].Active != "failed" {
		t.Errorf("units[0].Active = %q", units[0].Active)
	}
	if units[0].Description != "Refresh fwupd metadata and update motd" {
		t.Errorf("units[0].Description = %q", units[0].Description)
	}

	// Multi-word descriptions get joined back together
	if units[1].Description != "Failure handling of the snapd snap" {
		t.Errorf("units[1].Description = %q (multi-word join broken)", units[1].Description)
	}

	// Header / footer / blank lines are skipped
	clean := FailedUnits(`  UNIT  LOAD  ACTIVE  SUB  DESCRIPTION

LOAD = Reflects whether...
0 loaded units listed.`)
	if len(clean) != 0 {
		t.Errorf("non-bullet lines should be skipped: got %v", clean)
	}

	// Empty input
	if got := FailedUnits(""); len(got) != 0 {
		t.Errorf("empty input: got %v", got)
	}
}

func TestIPRoutes(t *testing.T) {
	routes := IPRoutes(fixture(t, "ip_route_typical.txt"))
	if len(routes) != 5 {
		t.Fatalf("got %d routes, want 5", len(routes))
	}

	// Default route: via gateway, dev, src, metric all populated.
	def := routes[0]
	if def.Destination != "default" {
		t.Errorf("default destination = %q", def.Destination)
	}
	if def.Via != "192.168.1.1" {
		t.Errorf("default via = %q, want 192.168.1.1", def.Via)
	}
	if def.Device != "enp0s31f6" {
		t.Errorf("default dev = %q", def.Device)
	}
	if def.Source != "192.168.1.50" {
		t.Errorf("default src = %q", def.Source)
	}
	if def.Metric != "100" {
		t.Errorf("default metric = %q", def.Metric)
	}

	// Tailscale route: dev set, no via (link-scope), no src on this line.
	ts := routes[1]
	if ts.Destination != "10.0.0.0/8" {
		t.Errorf("ts destination = %q", ts.Destination)
	}
	if ts.Device != "tailscale0" {
		t.Errorf("ts dev = %q", ts.Device)
	}
	if ts.Via != "" {
		t.Errorf("ts via should be empty (link route), got %q", ts.Via)
	}
	if ts.Scope != "link" {
		t.Errorf("ts scope = %q", ts.Scope)
	}

	// Empty input
	if got := IPRoutes(""); len(got) != 0 {
		t.Errorf("empty input: got %v", got)
	}
}

func TestTailscaleStatusJSON(t *testing.T) {
	status, err := TailscaleStatusJSON(fixture(t, "tailscale_status_typical.json"))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if status == nil {
		t.Fatal("status is nil on a non-empty input")
	}
	if status.BackendState != "Running" {
		t.Errorf("BackendState = %q, want Running", status.BackendState)
	}

	// Self
	if status.Self.HostName != "thor" {
		t.Errorf("Self.HostName = %q, want thor", status.Self.HostName)
	}
	if got, want := len(status.Self.TailscaleIPs), 2; got != want {
		t.Errorf("Self.TailscaleIPs len = %d, want %d", got, want)
	}

	// Peers — order is map-iteration so we look up by hostname
	if len(status.Peers) != 2 {
		t.Fatalf("got %d peers, want 2", len(status.Peers))
	}
	byHost := map[string]TailscalePeer{}
	for _, p := range status.Peers {
		byHost[p.HostName] = p
	}
	laptop, ok := byHost["laptop"]
	if !ok {
		t.Fatal("missing laptop peer")
	}
	if !laptop.Online {
		t.Error("laptop should be online")
	}
	if laptop.OS != "macOS" {
		t.Errorf("laptop.OS = %q, want macOS", laptop.OS)
	}
	if laptop.RxBytes != 1024 {
		t.Errorf("laptop.RxBytes = %d, want 1024", laptop.RxBytes)
	}

	phone, ok := byHost["phone"]
	if !ok {
		t.Fatal("missing phone peer")
	}
	if phone.Online {
		t.Error("phone should be offline")
	}

	// Empty input is well-behaved
	if got, err := TailscaleStatusJSON(""); err != nil || got != nil {
		t.Errorf("empty input: got=%+v err=%v, want (nil, nil)", got, err)
	}

	// Garbage input returns an error
	if _, err := TailscaleStatusJSON("not json"); err == nil {
		t.Error("expected error on garbage input")
	}
}

func TestIPAddresses(t *testing.T) {
	ifaces := IPAddresses(fixture(t, "ip_a_typical.txt"))
	if len(ifaces) != 3 {
		t.Fatalf("got %d interfaces, want 3", len(ifaces))
	}

	// lo: loopback, no MAC populated, has 127.0.0.1/8 + ::1/128.
	lo := ifaces[0]
	if lo.Name != "lo" || lo.Index != 1 {
		t.Errorf("lo: name=%q index=%d", lo.Name, lo.Index)
	}
	if lo.LinkType != "loopback" {
		t.Errorf("lo.link_type = %q, want loopback", lo.LinkType)
	}
	if lo.MAC != "" {
		t.Errorf("lo.mac = %q, expected empty for loopback", lo.MAC)
	}
	if len(lo.IPv4) != 1 || lo.IPv4[0] != "127.0.0.1/8" {
		t.Errorf("lo.ipv4 = %v", lo.IPv4)
	}
	if len(lo.IPv6) != 1 || lo.IPv6[0] != "::1/128" {
		t.Errorf("lo.ipv6 = %v", lo.IPv6)
	}

	// enp0s31f6: real ethernet, UP, has v4 + v6.
	eth := ifaces[1]
	if eth.Name != "enp0s31f6" {
		t.Errorf("eth.name = %q", eth.Name)
	}
	if eth.State != "UP" {
		t.Errorf("eth.state = %q, want UP", eth.State)
	}
	if eth.MTU != 1500 {
		t.Errorf("eth.mtu = %d, want 1500", eth.MTU)
	}
	if eth.MAC != "aa:bb:cc:dd:ee:ff" {
		t.Errorf("eth.mac = %q", eth.MAC)
	}
	if len(eth.IPv4) != 1 || eth.IPv4[0] != "192.168.1.50/24" {
		t.Errorf("eth.ipv4 = %v", eth.IPv4)
	}

	// docker0: DOWN with NO-CARRIER, MAC present, single v4.
	d := ifaces[2]
	if d.Name != "docker0" {
		t.Errorf("docker0 name=%q", d.Name)
	}
	if d.State != "DOWN" {
		t.Errorf("docker0 state=%q, want DOWN", d.State)
	}
	if len(d.IPv4) != 1 || d.IPv4[0] != "172.17.0.1/16" {
		t.Errorf("docker0.ipv4 = %v", d.IPv4)
	}
	if len(d.IPv6) != 0 {
		t.Errorf("docker0.ipv6 = %v, want empty", d.IPv6)
	}

	// Empty input is well-behaved.
	if got := IPAddresses(""); len(got) != 0 {
		t.Errorf("IPAddresses(\"\") = %v, want empty", got)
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
