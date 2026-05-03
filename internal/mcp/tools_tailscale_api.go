package mcp

import (
	"context"

	"github.com/jasondillingham/homelab-status-mcp/internal/tailscale"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func (s *Server) registerTailscaleDevices() {
	type Input struct{}
	mcp.AddTool(s.mcpServer,
		&mcp.Tool{
			Name: "tailscale_devices",
			Description: "List every device in your tailnet via the Tailscale API. Complements " +
				"tailscale_peers (which reads `tailscale status` from a single host) by surfacing devices " +
				"the MCP host can't SSH to: phones, NAS appliances, ephemeral nodes, etc. Returns " +
				"per-device id, name, hostname, OS, tailnet IPs, last_seen + last_seen_minutes_ago, " +
				"online flag (true when last_seen_minutes_ago < online_threshold_minutes — surfaced at " +
				"the top level so callers know how it was computed and can re-threshold against the raw " +
				"minutes if they need different semantics), client version, advertised + enabled subnet " +
				"routes, key expiry. Reads TAILSCALE_API_TOKEN / TAILSCALE_TAILNET env vars.",
		},
		func(ctx context.Context, req *mcp.CallToolRequest, in Input) (*mcp.CallToolResult, any, error) {
			token, tailnet, err := tailscale.EnvCredentials()
			if err != nil {
				return errResult(err.Error()), nil, nil
			}
			client := tailscale.NewClient(token, tailnet)
			devices, err := client.ListDevices(ctx)
			if err != nil {
				return errResult(err.Error()), nil, nil
			}
			online, withUpdate, withRoutes := 0, 0, 0
			for _, d := range devices {
				if d.Online {
					online++
				}
				if d.UpdateAvailable {
					withUpdate++
				}
				if len(d.AdvertisedRoutes) > 0 {
					withRoutes++
				}
			}
			return textResult(jsonResult(map[string]any{
				"tailnet":                  tailnet,
				"device_count":             len(devices),
				"online_count":             online,
				"online_threshold_minutes": tailscale.OnlineThresholdMinutes,
				"updates_available":        withUpdate,
				"route_advertisers":        withRoutes,
				"devices":                  devices,
			})), nil, nil
		},
	)
}
