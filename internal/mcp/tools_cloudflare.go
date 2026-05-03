package mcp

import (
	"context"

	"github.com/jasondillingham/homelab-status-mcp/internal/cloudflare"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func (s *Server) registerCloudflareZones() {
	type Input struct{}
	mcp.AddTool(s.mcpServer,
		&mcp.Tool{
			Name: "cloudflare_zones",
			Description: "List Cloudflare zones (DNS sites) visible to the configured API token. Returns each " +
				"zone's name, status, plan, name servers, and timestamps. Reads credentials from the " +
				"CLOUDFLARE_API_TOKEN env var. Generate a scoped token at dash.cloudflare.com/profile/api-tokens " +
				"with at least Zone Read permission.",
		},
		func(ctx context.Context, req *mcp.CallToolRequest, in Input) (*mcp.CallToolResult, any, error) {
			token, err := cloudflare.EnvCredentials()
			if err != nil {
				return errResult(err.Error()), nil, nil
			}
			client := cloudflare.NewClient(token)
			zones, err := client.ListZones(ctx)
			if err != nil {
				return errResult(err.Error()), nil, nil
			}
			activeCount := 0
			for _, z := range zones {
				if z.Status == "active" {
					activeCount++
				}
			}
			return textResult(jsonResult(map[string]any{
				"zone_count":   len(zones),
				"active_count": activeCount,
				"zones":        zones,
			})), nil, nil
		},
	)
}
