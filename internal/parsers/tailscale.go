package parsers

import (
	"encoding/json"
	"strings"
	"time"
)

// TailscalePeer is one peer entry from `tailscale status --json`.
type TailscalePeer struct {
	HostName     string   `json:"hostname"`
	DNSName      string   `json:"dns_name,omitempty"`
	OS           string   `json:"os,omitempty"`
	TailscaleIPs []string `json:"tailscale_ips,omitempty"`
	Online       bool     `json:"online"`
	LastSeen     string   `json:"last_seen,omitempty"`
	RxBytes      int64    `json:"rx_bytes,omitempty"`
	TxBytes      int64    `json:"tx_bytes,omitempty"`
}

// TailscaleSelf is the calling host's own tailnet identity.
type TailscaleSelf struct {
	HostName     string   `json:"hostname"`
	DNSName      string   `json:"dns_name,omitempty"`
	OS           string   `json:"os,omitempty"`
	TailscaleIPs []string `json:"tailscale_ips,omitempty"`
}

// TailscaleStatus is the parsed shape of `tailscale status --json` output.
type TailscaleStatus struct {
	BackendState string          `json:"backend_state"`
	Self         TailscaleSelf   `json:"self"`
	Peers        []TailscalePeer `json:"peers"`
}

// rawTailscaleStatus mirrors the subset of `tailscale status --json` we care
// about. Keys are PascalCase in the upstream output; we re-shape into
// snake_case via TailscaleStatus for the MCP response.
type rawTailscaleStatus struct {
	BackendState string                 `json:"BackendState"`
	Self         *rawTailscalePeer      `json:"Self"`
	Peer         map[string]*rawTailscalePeer `json:"Peer"`
}

type rawTailscalePeer struct {
	HostName     string    `json:"HostName"`
	DNSName      string    `json:"DNSName"`
	OS           string    `json:"OS"`
	TailscaleIPs []string  `json:"TailscaleIPs"`
	Online       bool      `json:"Online"`
	LastSeen     time.Time `json:"LastSeen"`
	RxBytes      int64     `json:"RxBytes"`
	TxBytes      int64     `json:"TxBytes"`
}

// TailscaleStatusJSON parses `tailscale status --json` output into a
// reshaped struct that's friendlier for MCP consumers (snake_case fields,
// flatter peer list, formatted timestamps). Returns an error if the input
// isn't valid JSON or doesn't have the expected top-level keys.
func TailscaleStatusJSON(out string) (*TailscaleStatus, error) {
	out = strings.TrimSpace(out)
	if out == "" {
		return nil, nil
	}
	var raw rawTailscaleStatus
	if err := json.Unmarshal([]byte(out), &raw); err != nil {
		return nil, err
	}

	parsed := &TailscaleStatus{BackendState: raw.BackendState}
	if raw.Self != nil {
		parsed.Self = TailscaleSelf{
			HostName:     raw.Self.HostName,
			DNSName:      raw.Self.DNSName,
			OS:           raw.Self.OS,
			TailscaleIPs: raw.Self.TailscaleIPs,
		}
	}
	for _, p := range raw.Peer {
		entry := TailscalePeer{
			HostName:     p.HostName,
			DNSName:      p.DNSName,
			OS:           p.OS,
			TailscaleIPs: p.TailscaleIPs,
			Online:       p.Online,
			RxBytes:      p.RxBytes,
			TxBytes:      p.TxBytes,
		}
		if !p.LastSeen.IsZero() {
			entry.LastSeen = p.LastSeen.UTC().Format(time.RFC3339)
		}
		parsed.Peers = append(parsed.Peers, entry)
	}
	return parsed, nil
}
