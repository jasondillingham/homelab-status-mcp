package mcp

import (
	"context"

	"github.com/jasondillingham/homelab-status-mcp/internal/synology"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func (s *Server) registerSynologyVolumes() {
	type Input struct {
		BaseURL string `json:"base_url,omitempty" jsonschema:"Override SYNOLOGY_BASE_URL env var. Use the DSM root e.g. http://nas:5000. Most callers leave this empty and rely on the env var."`
	}
	mcp.AddTool(s.mcpServer,
		&mcp.Tool{
			Name: "synology_volumes",
			Description: "Fetch volume status from a Synology DSM NAS. Returns each volume's id, status, " +
				"filesystem type, RAID config, and total/used/free size in GB. Reads credentials from " +
				"SYNOLOGY_BASE_URL/USERNAME/PASSWORD environment variables (set them where the MCP server " +
				"runs — passing passwords through MCP inputs would log them to the conversation).",
		},
		func(ctx context.Context, req *mcp.CallToolRequest, in Input) (*mcp.CallToolResult, any, error) {
			envBase, username, password, err := synology.EnvCredentials()
			if err != nil {
				return errResult(err.Error()), nil, nil
			}
			baseURL := in.BaseURL
			if baseURL == "" {
				baseURL = envBase
			}
			client, err := synology.NewClient(baseURL, username, password)
			if err != nil {
				return errResult(err.Error()), nil, nil
			}
			vols, err := client.LoadVolumes(ctx)
			if err != nil {
				return errResult(err.Error()), nil, nil
			}

			degraded := 0
			for _, v := range vols {
				if v.Status != "normal" {
					degraded++
				}
			}
			return textResult(jsonResult(map[string]any{
				"base_url":      baseURL,
				"volume_count":  len(vols),
				"degraded_count": degraded,
				"volumes":       vols,
			})), nil, nil
		},
	)
}
