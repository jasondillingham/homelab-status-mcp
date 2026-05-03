package mcp

import (
	"context"
	"fmt"

	"github.com/jasondillingham/homelab-status-mcp/internal/parsers"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func (s *Server) registerDockerPS() {
	type Input struct {
		Host string `json:"host" jsonschema:"Host alias from config (required)"`
		All  bool   `json:"all,omitempty" jsonschema:"Include stopped containers (default: false — running only)"`
	}
	mcp.AddTool(s.mcpServer,
		&mcp.Tool{
			Name:        "docker_ps",
			Description: "List Docker containers on a host. Returns id, names, image, status, state, ports, created_at.",
		},
		func(ctx context.Context, req *mcp.CallToolRequest, in Input) (*mcp.CallToolResult, any, error) {
			if in.Host == "" {
				return errResult("host is required"), nil, nil
			}
			if res := s.assertHostAllowsPrefix(in.Host, "docker_ps", "docker ps"); res != nil {
				return res, nil, nil
			}
			cmd := `docker ps --format '{{json .}}'`
			if in.All {
				cmd = `docker ps -a --format '{{json .}}'`
			}
			out, err := s.runOnHost(ctx, in.Host, "docker_ps", cmd)
			if err != nil {
				return errResult(err.Error()), nil, nil
			}
			containers := parsers.DockerPS(out)
			return textResult(jsonResult(map[string]any{
				"host":       in.Host,
				"count":      len(containers),
				"containers": containers,
			})), nil, nil
		},
	)
}

func (s *Server) registerDockerLogs() {
	type Input struct {
		Host      string `json:"host" jsonschema:"Host alias from config (required)"`
		Container string `json:"container" jsonschema:"Container name or id (required)"`
		Lines     int    `json:"lines,omitempty" jsonschema:"Number of lines to tail (default 50, max 1000)"`
	}
	mcp.AddTool(s.mcpServer,
		&mcp.Tool{
			Name:        "docker_logs",
			Description: "Tail recent log lines from a Docker container.",
		},
		func(ctx context.Context, req *mcp.CallToolRequest, in Input) (*mcp.CallToolResult, any, error) {
			if in.Host == "" {
				return errResult("host is required"), nil, nil
			}
			if res := s.assertHostAllowsPrefix(in.Host, "docker_logs", "docker logs"); res != nil {
				return res, nil, nil
			}
			if err := validateContainer(in.Container); err != nil {
				return errResult(err.Error()), nil, nil
			}
			lines := in.Lines
			if lines == 0 {
				lines = 50
			}
			if err := validateLines(lines, 1000); err != nil {
				return errResult(err.Error()), nil, nil
			}
			cmd := fmt.Sprintf("docker logs --tail %d %s", lines, in.Container)
			out, err := s.runOnHost(ctx, in.Host, "docker_logs", cmd)
			if err != nil {
				return errResult(err.Error()), nil, nil
			}
			return textResult(out), nil, nil
		},
	)
}
