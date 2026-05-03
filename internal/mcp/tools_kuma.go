package mcp

import (
	"context"
	"fmt"

	"github.com/jasondillingham/homelab-status-mcp/internal/uptimekuma"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func (s *Server) registerKumaStatus() {
	type Input struct {
		BaseURL string `json:"base_url" jsonschema:"Base URL of the Uptime Kuma instance — e.g. http://10.0.0.10:3001 (required)"`
		Slug    string `json:"slug" jsonschema:"Public status-page slug — the segment after /status/ in the Kuma URL (required)"`
	}
	mcp.AddTool(s.mcpServer,
		&mcp.Tool{
			Name: "kuma_status",
			Description: "Fetch monitor status from an Uptime Kuma instance's public status page. Returns each " +
				"monitor's name + latest heartbeat (up/down/pending/maintenance + ping time + last-checked) plus " +
				"an overall up/down/total summary. Hits two unauthenticated endpoints: /api/status-page/<slug> " +
				"and /api/status-page/heartbeat/<slug>. Requires the Kuma instance to have a public status page " +
				"configured for the given slug.",
		},
		func(ctx context.Context, req *mcp.CallToolRequest, in Input) (*mcp.CallToolResult, any, error) {
			if in.BaseURL == "" {
				return errResult("base_url is required"), nil, nil
			}
			if in.Slug == "" {
				return errResult("slug is required"), nil, nil
			}
			client, err := uptimekuma.NewClient(in.BaseURL)
			if err != nil {
				return errResult(fmt.Sprintf("uptime kuma client: %v", err)), nil, nil
			}
			page, err := client.GetStatus(ctx, in.Slug)
			if err != nil {
				return errResult(err.Error()), nil, nil
			}
			return textResult(jsonResult(map[string]any{
				"base_url":       in.BaseURL,
				"slug":           in.Slug,
				"title":          page.Title,
				"description":    page.Description,
				"monitors":       page.Monitors,
				"heartbeats":     page.Heartbeats,
				"overall_up":     page.OverallUp,
				"overall_down":   page.OverallDown,
				"overall_total":  page.OverallTotal,
			})), nil, nil
		},
	)
}
