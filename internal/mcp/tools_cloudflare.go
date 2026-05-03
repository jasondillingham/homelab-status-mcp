package mcp

import (
	"context"

	"github.com/jasondillingham/homelab-status-mcp/internal/cloudflare"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// resolveCloudflareAccountID returns the account ID to use: env var if set,
// otherwise the first account the token can see. Centralized so the pages
// and tunnels tools share the same lookup behavior.
func resolveCloudflareAccountID(ctx context.Context, client *cloudflare.Client) (string, error) {
	if id := cloudflare.EnvAccountID(); id != "" {
		return id, nil
	}
	return client.ResolveAccountID(ctx)
}

func (s *Server) registerCloudflarePages() {
	type Input struct {
		AccountID string `json:"account_id,omitempty" jsonschema:"Override CLOUDFLARE_ACCOUNT_ID env var. Leave empty to use the env var or auto-resolve to the first account the token can see."`
	}
	mcp.AddTool(s.mcpServer,
		&mcp.Tool{
			Name: "cloudflare_pages",
			Description: "List Cloudflare Pages projects under an account. Returns each project's name, " +
				"domains, production branch, and the latest deployment (id, URL, environment, build status). " +
				"Account ID resolved from CLOUDFLARE_ACCOUNT_ID env var, or auto-detected as the first " +
				"account the token can see.",
		},
		func(ctx context.Context, req *mcp.CallToolRequest, in Input) (*mcp.CallToolResult, any, error) {
			token, err := cloudflare.EnvCredentials()
			if err != nil {
				return errResult(err.Error()), nil, nil
			}
			client := cloudflare.NewClient(token)
			accountID := in.AccountID
			if accountID == "" {
				accountID, err = resolveCloudflareAccountID(ctx, client)
				if err != nil {
					return errResult(err.Error()), nil, nil
				}
			}
			projects, err := client.ListPagesProjects(ctx, accountID)
			if err != nil {
				return errResult(err.Error()), nil, nil
			}
			return textResult(jsonResult(map[string]any{
				"account_id":    accountID,
				"project_count": len(projects),
				"projects":      projects,
			})), nil, nil
		},
	)
}

func (s *Server) registerCloudflareTunnels() {
	type Input struct {
		AccountID string `json:"account_id,omitempty" jsonschema:"Override CLOUDFLARE_ACCOUNT_ID env var. Leave empty to use the env var or auto-resolve."`
	}
	mcp.AddTool(s.mcpServer,
		&mcp.Tool{
			Name: "cloudflare_tunnels",
			Description: "List active cloudflared tunnels under an account. Returns each tunnel's id, name, " +
				"status, created_at, and the count of currently-active connections. Excludes deleted tunnels. " +
				"Account ID resolved the same way as cloudflare_pages.",
		},
		func(ctx context.Context, req *mcp.CallToolRequest, in Input) (*mcp.CallToolResult, any, error) {
			token, err := cloudflare.EnvCredentials()
			if err != nil {
				return errResult(err.Error()), nil, nil
			}
			client := cloudflare.NewClient(token)
			accountID := in.AccountID
			if accountID == "" {
				accountID, err = resolveCloudflareAccountID(ctx, client)
				if err != nil {
					return errResult(err.Error()), nil, nil
				}
			}
			tunnels, err := client.ListTunnels(ctx, accountID)
			if err != nil {
				return errResult(err.Error()), nil, nil
			}
			return textResult(jsonResult(map[string]any{
				"account_id":   accountID,
				"tunnel_count": len(tunnels),
				"tunnels":      tunnels,
			})), nil, nil
		},
	)
}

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
