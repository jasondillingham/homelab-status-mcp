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

func (s *Server) registerCloudflareDNSRecords() {
	type Input struct {
		ZoneID     string `json:"zone_id,omitempty" jsonschema:"Zone ID. Either this or zone_name is required."`
		ZoneName   string `json:"zone_name,omitempty" jsonschema:"Zone name (e.g. styxvanguard.com). If set, the tool resolves it to an ID via /zones?name= and uses that. Saves the caller from looking up the ID by hand."`
		RecordType string `json:"type,omitempty" jsonschema:"Filter by record type — A, AAAA, CNAME, TXT, MX, NS, SRV, etc. Omit for all types."`
	}
	mcp.AddTool(s.mcpServer,
		&mcp.Tool{
			Name: "cloudflare_dns_records",
			Description: "List DNS records for a Cloudflare zone. Returns each record's type, name, content, " +
				"TTL, and whether it's proxied through Cloudflare. Pass zone_id or zone_name (the tool resolves " +
				"name → id automatically). Optionally filter by record type.",
		},
		func(ctx context.Context, req *mcp.CallToolRequest, in Input) (*mcp.CallToolResult, any, error) {
			if in.ZoneID == "" && in.ZoneName == "" {
				return errResult("either zone_id or zone_name is required"), nil, nil
			}
			token, err := cloudflare.EnvCredentials()
			if err != nil {
				return errResult(err.Error()), nil, nil
			}
			client := cloudflare.NewClient(token)
			zoneID := in.ZoneID
			if zoneID == "" {
				zoneID, err = client.ResolveZoneID(ctx, in.ZoneName)
				if err != nil {
					return errResult(err.Error()), nil, nil
				}
			}
			records, err := client.ListDNSRecords(ctx, zoneID, in.RecordType)
			if err != nil {
				return errResult(err.Error()), nil, nil
			}
			return textResult(jsonResult(map[string]any{
				"zone_id":      zoneID,
				"zone_name":    in.ZoneName,
				"type_filter":  in.RecordType,
				"record_count": len(records),
				"records":      records,
			})), nil, nil
		},
	)
}

func (s *Server) registerCloudflarePagesDeployments() {
	type Input struct {
		ProjectName string `json:"project_name" jsonschema:"Pages project name (required)"`
		AccountID   string `json:"account_id,omitempty" jsonschema:"Override CLOUDFLARE_ACCOUNT_ID. Leave empty to auto-resolve."`
		Limit       int    `json:"limit,omitempty" jsonschema:"How many recent deployments to fetch. Default 10, max 50."`
	}
	mcp.AddTool(s.mcpServer,
		&mcp.Tool{
			Name: "cloudflare_pages_deployments",
			Description: "List recent deployments for a Cloudflare Pages project. Returns each deployment's id, " +
				"environment, build status, and timestamps. Useful for answering 'did the latest deploy succeed?' " +
				"or 'when was the last production push?'",
		},
		func(ctx context.Context, req *mcp.CallToolRequest, in Input) (*mcp.CallToolResult, any, error) {
			if in.ProjectName == "" {
				return errResult("project_name is required"), nil, nil
			}
			limit := in.Limit
			if limit == 0 {
				limit = 10
			}
			if limit > 50 {
				return errResult("limit must be 50 or less"), nil, nil
			}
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
			deployments, err := client.ListPagesDeployments(ctx, accountID, in.ProjectName, limit)
			if err != nil {
				return errResult(err.Error()), nil, nil
			}
			return textResult(jsonResult(map[string]any{
				"account_id":       accountID,
				"project_name":     in.ProjectName,
				"deployment_count": len(deployments),
				"deployments":      deployments,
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
