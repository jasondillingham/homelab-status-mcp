package mcp

import (
	"context"
	"fmt"
	"strings"

	"github.com/jasondillingham/homelab-status-mcp/internal/parsers"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func (s *Server) registerSystemctlStatus() {
	type Input struct {
		Host string `json:"host" jsonschema:"Host alias from config (required)"`
		Unit string `json:"unit" jsonschema:"systemd unit name — e.g. nginx.service or docker (required)"`
	}
	mcp.AddTool(s.mcpServer,
		&mcp.Tool{
			Name:        "systemctl_status",
			Description: "Show systemd unit status: active state, last state change, recent log tail.",
		},
		func(ctx context.Context, req *mcp.CallToolRequest, in Input) (*mcp.CallToolResult, any, error) {
			if in.Host == "" {
				return errResult("host is required"), nil, nil
			}
			if res := s.assertHostAllowsPrefix(in.Host, "systemctl_status", "systemctl status"); res != nil {
				return res, nil, nil
			}
			if err := validateUnit(in.Unit); err != nil {
				return errResult(err.Error()), nil, nil
			}
			cmd := fmt.Sprintf("systemctl status %s", in.Unit)
			out, err := s.runOnHost(ctx, in.Host, "systemctl_status", cmd)
			// systemctl status returns non-zero when unit is failed/inactive — that's
			// useful information, not an error to propagate.
			if err != nil && out == "" {
				return errResult(err.Error()), nil, nil
			}
			return textResult(out), nil, nil
		},
	)
}

func (s *Server) registerFailedServices() {
	type Input struct {
		Host string `json:"host" jsonschema:"Host alias from config (required)"`
	}
	mcp.AddTool(s.mcpServer,
		&mcp.Tool{
			Name: "failed_services",
			Description: "List systemd units in the `failed` state on a host. Parses " +
				"`systemctl list-units --state=failed --no-pager` into structured per-unit JSON: " +
				"unit name, load state, active state, sub state, description. Useful for answering " +
				"'is anything broken on host X?' in one tool call instead of triaging blindly.",
		},
		func(ctx context.Context, req *mcp.CallToolRequest, in Input) (*mcp.CallToolResult, any, error) {
			if in.Host == "" {
				return errResult("host is required"), nil, nil
			}
			if res := s.assertHostAllowsPrefix(in.Host, "failed_services", "systemctl list-units"); res != nil {
				return res, nil, nil
			}
			cmd := "systemctl list-units --state=failed --no-pager"
			out, err := s.runOnHost(ctx, in.Host, "failed_services", cmd)
			if err != nil {
				return errResult(err.Error()), nil, nil
			}
			units := parsers.FailedUnits(out)
			return textResult(jsonResult(map[string]any{
				"host":         in.Host,
				"failed_count": len(units),
				"units":        units,
			})), nil, nil
		},
	)
}

func (s *Server) registerJournalctlTail() {
	type Input struct {
		Host  string `json:"host" jsonschema:"Host alias from config (required)"`
		Unit  string `json:"unit" jsonschema:"systemd unit name to read logs from (required)"`
		Lines int    `json:"lines,omitempty" jsonschema:"Number of recent lines (default 50, max 1000)"`
	}
	mcp.AddTool(s.mcpServer,
		&mcp.Tool{
			Name:        "journalctl_tail",
			Description: "Tail recent journalctl entries for a systemd unit. Useful for debugging service failures.",
		},
		func(ctx context.Context, req *mcp.CallToolRequest, in Input) (*mcp.CallToolResult, any, error) {
			if in.Host == "" {
				return errResult("host is required"), nil, nil
			}
			if res := s.assertHostAllowsPrefix(in.Host, "journalctl_tail", "journalctl -u"); res != nil {
				return res, nil, nil
			}
			if err := validateUnit(in.Unit); err != nil {
				return errResult(err.Error()), nil, nil
			}
			lines := in.Lines
			if lines == 0 {
				lines = 50
			}
			if err := validateLines(lines, 1000); err != nil {
				return errResult(err.Error()), nil, nil
			}
			cmd := fmt.Sprintf("journalctl -u %s -n %d --no-pager", in.Unit, lines)
			out, err := s.runOnHost(ctx, in.Host, "journalctl_tail", cmd)
			if err != nil {
				return errResult(err.Error()), nil, nil
			}
			// Distinguish "no journal entries" from "logs returned" — empty
			// output happens when the unit exists but hasn't logged anything
			// recent. Returning a literal empty string is confusing UX.
			if strings.TrimSpace(out) == "" {
				return textResult(fmt.Sprintf("(no journal entries for unit %q on %s — unit may exist but has no recent logs in the journal)", in.Unit, in.Host)), nil, nil
			}
			return textResult(out), nil, nil
		},
	)
}
