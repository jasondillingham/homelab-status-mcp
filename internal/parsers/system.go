package parsers

import (
	"regexp"
	"strconv"
	"strings"
)

// LoadAvg parses the load average out of `uptime` output.
// Example: "16:25:20 up 16 days,  4:52,  2 users,  load average: 7.30, 6.95, 3.73"
func LoadAvg(uptimeOut string) (oneM, fiveM, fifteenM float64, ok bool) {
	idx := strings.Index(uptimeOut, "load average:")
	if idx == -1 {
		return 0, 0, 0, false
	}
	rest := strings.TrimSpace(uptimeOut[idx+len("load average:"):])
	parts := strings.Split(rest, ",")
	if len(parts) < 3 {
		return 0, 0, 0, false
	}
	parse := func(s string) float64 {
		f, _ := strconv.ParseFloat(strings.TrimSpace(s), 64)
		return f
	}
	return parse(parts[0]), parse(parts[1]), parse(parts[2]), true
}

// UptimePretty extracts the human-readable uptime from `uptime -p` output.
// Example: "up 16 days, 4 hours, 52 minutes"
func UptimePretty(uptimePOut string) string {
	return strings.TrimSpace(uptimePOut)
}

// FreeBytes parses `free -b` output and returns total/used/free for memory in bytes.
// Falls back to zeros if the format isn't recognized.
func FreeBytes(freeOut string) (total, used, free int64) {
	for _, line := range strings.Split(freeOut, "\n") {
		f := strings.Fields(line)
		if len(f) >= 4 && strings.HasPrefix(f[0], "Mem:") {
			total, _ = strconv.ParseInt(f[1], 10, 64)
			used, _ = strconv.ParseInt(f[2], 10, 64)
			free, _ = strconv.ParseInt(f[3], 10, 64)
			return
		}
	}
	return
}

// DiskUsage parses `df -PB1` output: Filesystem 1B-blocks Used Available Capacity Mounted on
type DiskMount struct {
	Filesystem string  `json:"filesystem"`
	Total      int64   `json:"total_bytes"`
	Used       int64   `json:"used_bytes"`
	Available  int64   `json:"available_bytes"`
	UsePercent float64 `json:"use_percent"`
	MountedOn  string  `json:"mounted_on"`
}

func DiskUsage(dfOut string) []DiskMount {
	var out []DiskMount
	lines := strings.Split(dfOut, "\n")
	for i, line := range lines {
		if i == 0 {
			continue
		}
		f := strings.Fields(line)
		if len(f) < 6 {
			continue
		}
		// Skip pseudo filesystems — covers the common cgroup, sysfs, proc,
		// and container-runtime entries that aren't real disks.
		if isPseudoFS(f[0]) {
			continue
		}
		total, _ := strconv.ParseInt(f[1], 10, 64)
		used, _ := strconv.ParseInt(f[2], 10, 64)
		avail, _ := strconv.ParseInt(f[3], 10, 64)
		pctStr := strings.TrimSuffix(f[4], "%")
		pct, _ := strconv.ParseFloat(pctStr, 64)
		out = append(out, DiskMount{
			Filesystem: f[0],
			Total:      total,
			Used:       used,
			Available:  avail,
			UsePercent: pct,
			MountedOn:  f[5],
		})
	}
	return out
}

// isPseudoFS reports whether the named filesystem is a kernel/runtime pseudo
// filesystem rather than a real block device. Used by DiskUsage to keep the
// listing focused on disks the operator actually cares about.
func isPseudoFS(name string) bool {
	pseudoPrefixes := []string{
		"tmpfs", "devtmpfs", "udev", "overlay",
		"proc", "sysfs", "cgroup", "cgroup2",
		"efivarfs", "securityfs", "pstore", "bpf",
		"ramfs", "rpc_pipefs", "binfmt_misc",
		"fuse.gvfsd-fuse", "fuse.portal", "tracefs",
		"debugfs", "configfs", "hugetlbfs", "mqueue",
	}
	for _, p := range pseudoPrefixes {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

// PortListener represents one row of `ss -tlnp` output.
type PortListener struct {
	Address string `json:"address"`
	Port    int    `json:"port"`
	Process string `json:"process,omitempty"`
}

var ssRegex = regexp.MustCompile(`^[A-Z\-]+\s+\S+\s+\S+\s+(\S+)\s+\S+(?:\s+(.*))?$`)

func Listeners(ssOut string) []PortListener {
	var out []PortListener
	for _, line := range strings.Split(ssOut, "\n") {
		if !strings.HasPrefix(line, "LISTEN") {
			continue
		}
		// LISTEN  0  4096  *:22  *:*  users:(("sshd",pid=1234,fd=3))
		f := strings.Fields(line)
		if len(f) < 4 {
			continue
		}
		local := f[3] // e.g. *:22 or [::]:443
		addr, port := splitHostPort(local)
		portN, _ := strconv.Atoi(port)
		entry := PortListener{Address: addr, Port: portN}
		if len(f) > 5 {
			entry.Process = strings.Join(f[5:], " ")
		}
		out = append(out, entry)
	}
	return out
}

func splitHostPort(s string) (host, port string) {
	// Handle [::]:443 form
	if strings.HasPrefix(s, "[") {
		end := strings.LastIndex(s, "]:")
		if end != -1 {
			return s[1:end], s[end+2:]
		}
	}
	idx := strings.LastIndex(s, ":")
	if idx == -1 {
		return s, ""
	}
	return s[:idx], s[idx+1:]
}

// ProcessRow represents one row of `ps -eo` output (top N).
type ProcessRow struct {
	PID     int     `json:"pid"`
	User    string  `json:"user"`
	CPUPct  float64 `json:"cpu_pct"`
	MemPct  float64 `json:"mem_pct"`
	RSS     int64   `json:"rss_kb"`
	Command string  `json:"command"`
}

// Processes parses `ps -eo pid,user,pcpu,pmem,rss,comm --sort=-pcpu | head` output.
// Field order assumed: PID USER %CPU %MEM RSS COMMAND
func Processes(psOut string) []ProcessRow {
	var out []ProcessRow
	lines := strings.Split(psOut, "\n")
	for i, line := range lines {
		if i == 0 || strings.TrimSpace(line) == "" {
			continue
		}
		f := strings.Fields(line)
		if len(f) < 6 {
			continue
		}
		pid, _ := strconv.Atoi(f[0])
		cpu, _ := strconv.ParseFloat(f[2], 64)
		mem, _ := strconv.ParseFloat(f[3], 64)
		rss, _ := strconv.ParseInt(f[4], 10, 64)
		out = append(out, ProcessRow{
			PID:     pid,
			User:    f[1],
			CPUPct:  cpu,
			MemPct:  mem,
			RSS:     rss,
			Command: strings.Join(f[5:], " "),
		})
	}
	return out
}
