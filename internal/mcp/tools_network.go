package mcp

import (
	"context"

	"github.com/jasondillingham/homelab-status-mcp/internal/parsers"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func (s *Server) registerIPAddresses() {
	type Input struct {
		Host string `json:"host" jsonschema:"Host alias from config (required)"`
	}
	mcp.AddTool(s.mcpServer,
		&mcp.Tool{
			Name: "ip_addresses",
			Description: "List network interfaces and their IPs on a host. Parses `ip a` output into structured " +
				"per-interface JSON: index, name, state (UP/DOWN), MTU, link type, MAC address, IPv4 addresses, " +
				"IPv6 addresses. Useful for answering 'what's the LAN IP of X?' or 'is interface Y up?'",
		},
		func(ctx context.Context, req *mcp.CallToolRequest, in Input) (*mcp.CallToolResult, any, error) {
			if in.Host == "" {
				return errResult("host is required"), nil, nil
			}
			if res := s.assertHostAllowsPrefix(in.Host, "ip_addresses", "ip a"); res != nil {
				return res, nil, nil
			}
			out, err := s.runOnHost(ctx, in.Host, "ip_addresses", "ip a")
			if err != nil {
				return errResult(err.Error()), nil, nil
			}
			ifaces := parsers.IPAddresses(out)
			return textResult(jsonResult(map[string]any{
				"host":            in.Host,
				"interface_count": len(ifaces),
				"interfaces":      ifaces,
			})), nil, nil
		},
	)
}

func (s *Server) registerWGPeers() {
	type Input struct {
		Host string `json:"host" jsonschema:"Host alias from config (required)"`
	}
	mcp.AddTool(s.mcpServer,
		&mcp.Tool{
			Name: "wg_peers",
			Description: "List WireGuard interfaces and peers on a host. Parses `wg show` output into " +
				"structured per-interface, per-peer JSON: endpoint, allowed-ips, last-handshake, " +
				"transfer counts, persistent-keepalive interval.",
		},
		func(ctx context.Context, req *mcp.CallToolRequest, in Input) (*mcp.CallToolResult, any, error) {
			if in.Host == "" {
				return errResult("host is required"), nil, nil
			}
			if res := s.assertHostAllowsPrefix(in.Host, "wg_peers", "wg show"); res != nil {
				return res, nil, nil
			}
			out, err := s.runOnHost(ctx, in.Host, "wg_peers", "wg show")
			if err != nil {
				return errResult(err.Error()), nil, nil
			}
			interfaces := parsers.WGShow(out)
			peerCount := 0
			for _, iface := range interfaces {
				peerCount += len(iface.Peers)
			}
			return textResult(jsonResult(map[string]any{
				"host":             in.Host,
				"interface_count":  len(interfaces),
				"peer_count":       peerCount,
				"interfaces":       interfaces,
			})), nil, nil
		},
	)
}
