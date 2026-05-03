package parsers

import "strings"

// IPRoute is one entry from `ip route` output.
type IPRoute struct {
	Destination string `json:"destination"`     // CIDR or "default"
	Via         string `json:"via,omitempty"`   // gateway IP, when present
	Device      string `json:"dev,omitempty"`   // outgoing interface
	Source      string `json:"src,omitempty"`   // preferred source IP
	Scope       string `json:"scope,omitempty"` // global, link, host, etc.
	Metric      string `json:"metric,omitempty"`
}

// IPRoutes parses `ip route` output. Format is one route per line, e.g.:
//
//	default via 192.168.1.1 dev enp0s31f6 proto dhcp src 192.168.1.50 metric 100
//	192.168.1.0/24 dev enp0s31f6 proto kernel scope link src 192.168.1.50
//	100.97.248.28 dev tailscale0 proto static
//
// First field is always the destination. Remaining fields are key/value pairs
// (via X, dev Y, src Z, scope W, metric N). We extract a useful subset rather
// than capturing every field — these are the ones an operator usually cares
// about when answering "how does host X reach Y?"
func IPRoutes(out string) []IPRoute {
	var routes []IPRoute
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		r := IPRoute{Destination: fields[0]}
		for i := 1; i+1 < len(fields); i += 2 {
			key := fields[i]
			val := fields[i+1]
			switch key {
			case "via":
				r.Via = val
			case "dev":
				r.Device = val
			case "src":
				r.Source = val
			case "scope":
				r.Scope = val
			case "metric":
				r.Metric = val
			}
		}
		routes = append(routes, r)
	}
	return routes
}
