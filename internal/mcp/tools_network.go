package mcp

import (
	"context"
	"fmt"

	"github.com/jasondillingham/homelab-status-mcp/internal/parsers"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func (s *Server) registerNetworkRoutes() {
	type Input struct {
		Host string `json:"host" jsonschema:"Host alias from config (required)"`
	}
	mcp.AddTool(s.mcpServer,
		&mcp.Tool{
			Name: "network_routes",
			Description: "List the routing table on a host. Parses `ip route` output into structured " +
				"per-route JSON: destination CIDR, gateway (via), device, source IP, scope, metric. " +
				"Useful for answering 'how does host X reach the internet?' or 'is this traffic going " +
				"out the wireguard tunnel or the LAN interface?'",
		},
		func(ctx context.Context, req *mcp.CallToolRequest, in Input) (*mcp.CallToolResult, any, error) {
			if in.Host == "" {
				return errResult("host is required"), nil, nil
			}
			if res := s.assertHostAllowsPrefix(in.Host, "network_routes", "ip route"); res != nil {
				return res, nil, nil
			}
			out, err := s.runOnHost(ctx, in.Host, "network_routes", "ip route")
			if err != nil {
				return errResult(err.Error()), nil, nil
			}
			routes := parsers.IPRoutes(out)
			return textResult(jsonResult(map[string]any{
				"host":        in.Host,
				"route_count": len(routes),
				"routes":      routes,
			})), nil, nil
		},
	)
}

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

func (s *Server) registerTailscalePeers() {
	type Input struct {
		Host string `json:"host" jsonschema:"Host alias from config (required)"`
	}
	mcp.AddTool(s.mcpServer,
		&mcp.Tool{
			Name: "tailscale_peers",
			Description: "List Tailscale peers visible to a host. Parses `tailscale status --json` into structured " +
				"per-peer JSON: hostname, DNS name, OS, tailscale IPs, online status, last seen, transfer counts. " +
				"Useful for answering 'is X reachable on the tailnet?' or 'who's online right now?'",
		},
		func(ctx context.Context, req *mcp.CallToolRequest, in Input) (*mcp.CallToolResult, any, error) {
			if in.Host == "" {
				return errResult("host is required"), nil, nil
			}
			if res := s.assertHostAllowsPrefix(in.Host, "tailscale_peers", "tailscale status"); res != nil {
				return res, nil, nil
			}
			out, err := s.runOnHost(ctx, in.Host, "tailscale_peers", "tailscale status --json")
			if err != nil {
				return errResult(err.Error()), nil, nil
			}
			status, err := parsers.TailscaleStatusJSON(out)
			if err != nil {
				return errResult(fmt.Sprintf("parse tailscale status: %v", err)), nil, nil
			}
			if status == nil {
				return textResult(jsonResult(map[string]any{
					"host":  in.Host,
					"note":  "tailscale returned empty output — daemon may not be running",
				})), nil, nil
			}
			peerCount := len(status.Peers)
			onlineCount := 0
			for _, p := range status.Peers {
				if p.Online {
					onlineCount++
				}
			}
			return textResult(jsonResult(map[string]any{
				"host":          in.Host,
				"backend_state": status.BackendState,
				"self":          status.Self,
				"peer_count":    peerCount,
				"online_count":  onlineCount,
				"peers":         status.Peers,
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
