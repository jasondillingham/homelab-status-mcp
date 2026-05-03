package parsers

import (
	"strconv"
	"strings"
)

// IPInterface is one network interface block from `ip a` output.
type IPInterface struct {
	Index    int      `json:"index"`
	Name     string   `json:"name"`
	State    string   `json:"state,omitempty"`
	MTU      int      `json:"mtu,omitempty"`
	LinkType string   `json:"link_type,omitempty"`
	MAC      string   `json:"mac,omitempty"`
	IPv4     []string `json:"ipv4,omitempty"`
	IPv6     []string `json:"ipv6,omitempty"`
}

// IPAddresses parses the text output of `ip a` (a.k.a. `ip address show`) into
// structured per-interface entries. Recognizes interface header lines of the
// form `N: name: <FLAGS> mtu M ... state X ...` and the indented `link/ether`,
// `inet`, and `inet6` continuation lines beneath them.
func IPAddresses(out string) []IPInterface {
	var interfaces []IPInterface
	var cur *IPInterface

	flush := func() {
		if cur != nil {
			interfaces = append(interfaces, *cur)
			cur = nil
		}
	}

	for _, raw := range strings.Split(out, "\n") {
		line := strings.TrimRight(raw, " \t\r")
		if line == "" {
			continue
		}

		// Interface header lines start at column 0 and look like:
		//   2: enp0s31f6: <BROADCAST,MULTICAST,UP,LOWER_UP> mtu 1500 qdisc ... state UP ...
		if !strings.HasPrefix(raw, " ") && !strings.HasPrefix(raw, "\t") {
			if idx, name, ok := parseIPHeader(line); ok {
				flush()
				cur = &IPInterface{Index: idx, Name: name}
				cur.MTU = extractIntField(line, "mtu")
				cur.State = extractWordField(line, "state")
				continue
			}
		}

		if cur == nil {
			continue
		}

		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}

		switch {
		case strings.HasPrefix(fields[0], "link/"):
			cur.LinkType = strings.TrimPrefix(fields[0], "link/")
			if len(fields) >= 2 && cur.LinkType != "loopback" {
				cur.MAC = fields[1]
			}
		case fields[0] == "inet":
			cur.IPv4 = append(cur.IPv4, fields[1])
		case fields[0] == "inet6":
			cur.IPv6 = append(cur.IPv6, fields[1])
		}
	}
	flush()
	return interfaces
}

// parseIPHeader recognizes `N: name: <flags> ...` and returns (N, name, true).
// Returns (0, "", false) for any line that doesn't match.
func parseIPHeader(line string) (int, string, bool) {
	// Want exactly two leading colon-separated tokens before the flags.
	// Find the first two colons.
	first := strings.Index(line, ":")
	if first <= 0 {
		return 0, "", false
	}
	idxStr := line[:first]
	idx, err := strconv.Atoi(idxStr)
	if err != nil {
		return 0, "", false
	}
	rest := line[first+1:]
	second := strings.Index(rest, ":")
	if second <= 0 {
		return 0, "", false
	}
	name := strings.TrimSpace(rest[:second])
	if name == "" {
		return 0, "", false
	}
	return idx, name, true
}

// extractIntField finds `<key> <int>` in a space-separated string and returns
// the int. Returns 0 if not found or unparseable. Robust to varying field
// orders in `ip a`'s flag soup.
func extractIntField(line, key string) int {
	fields := strings.Fields(line)
	for i, f := range fields {
		if f == key && i+1 < len(fields) {
			n, err := strconv.Atoi(fields[i+1])
			if err == nil {
				return n
			}
		}
	}
	return 0
}

// extractWordField finds `<key> <word>` in a space-separated string and
// returns the word. Returns "" if not found.
func extractWordField(line, key string) string {
	fields := strings.Fields(line)
	for i, f := range fields {
		if f == key && i+1 < len(fields) {
			return fields[i+1]
		}
	}
	return ""
}
