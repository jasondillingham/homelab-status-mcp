package parsers

import (
	"strconv"
	"strings"
)

// WGInterface is one WireGuard interface block from `wg show` output.
type WGInterface struct {
	Name          string   `json:"name"`
	PublicKey     string   `json:"public_key,omitempty"`
	ListeningPort int      `json:"listening_port,omitempty"`
	Peers         []WGPeer `json:"peers"`
}

// WGPeer is one peer entry under a WireGuard interface.
type WGPeer struct {
	PublicKey       string `json:"public_key"`
	Endpoint        string `json:"endpoint,omitempty"`
	AllowedIPs      string `json:"allowed_ips,omitempty"`
	LatestHandshake string `json:"latest_handshake,omitempty"`
	Transfer        string `json:"transfer,omitempty"`
	KeepaliveSec    int    `json:"keepalive_sec,omitempty"`
}

// WGShow parses `wg show` output. The format is paragraph-style: an
// `interface:` line opens a block, followed by `key: value` lines for the
// interface itself, then zero or more `peer:` blocks each with their own
// key/value pairs.
//
// Returns one WGInterface per interface found. Returns an empty slice if
// no interfaces are reported (e.g. wireguard-tools installed but no tunnels
// configured).
func WGShow(out string) []WGInterface {
	var interfaces []WGInterface
	var cur *WGInterface
	var curPeer *WGPeer

	flushPeer := func() {
		if cur != nil && curPeer != nil {
			cur.Peers = append(cur.Peers, *curPeer)
			curPeer = nil
		}
	}

	for _, raw := range strings.Split(out, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		key, value, ok := splitKV(line)
		if !ok {
			continue
		}
		switch key {
		case "interface":
			flushPeer()
			if cur != nil {
				interfaces = append(interfaces, *cur)
			}
			cur = &WGInterface{Name: value}
		case "peer":
			flushPeer()
			curPeer = &WGPeer{PublicKey: value}
		case "public key":
			if curPeer == nil && cur != nil {
				cur.PublicKey = value
			}
		case "listening port":
			if cur != nil {
				cur.ListeningPort, _ = strconv.Atoi(value)
			}
		case "endpoint":
			if curPeer != nil {
				curPeer.Endpoint = value
			}
		case "allowed ips":
			if curPeer != nil {
				curPeer.AllowedIPs = value
			}
		case "latest handshake":
			if curPeer != nil {
				curPeer.LatestHandshake = value
			}
		case "transfer":
			if curPeer != nil {
				curPeer.Transfer = value
			}
		case "persistent keepalive":
			if curPeer != nil {
				// Format: "every 25 seconds"
				f := strings.Fields(value)
				if len(f) >= 2 {
					curPeer.KeepaliveSec, _ = strconv.Atoi(f[1])
				}
			}
		}
	}
	flushPeer()
	if cur != nil {
		interfaces = append(interfaces, *cur)
	}
	return interfaces
}

func splitKV(line string) (key, value string, ok bool) {
	idx := strings.Index(line, ":")
	if idx == -1 {
		return "", "", false
	}
	return strings.TrimSpace(line[:idx]), strings.TrimSpace(line[idx+1:]), true
}
