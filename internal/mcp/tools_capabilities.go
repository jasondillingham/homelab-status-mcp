package mcp

import (
	"context"
	"sort"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// alwaysOnTools is the list of tools that are registered regardless of any
// host's allowlist (they fan out to multiple commands or have no SSH command
// at all). host_capabilities reports them as always available.
var alwaysOnTools = []string{
	"summary",
	"host_status",
	"hosts",
	"host_capabilities",
}

func (s *Server) registerHostCapabilities() {
	type Input struct {
		Host string `json:"host,omitempty" jsonschema:"Specific host alias to report on (omit to report all configured hosts)"`
	}
	type capability struct {
		Tool           string `json:"tool"`
		AlwaysOn       bool   `json:"always_on,omitempty"`
		RequiredPrefix string `json:"required_prefix,omitempty"`
		Available      bool   `json:"available"`
	}
	type hostReport struct {
		Host          string       `json:"host"`
		Address       string       `json:"address"`
		AllowlistSize int          `json:"allowlist_size"`
		AvailableCount int         `json:"available_tool_count"`
		Capabilities  []capability `json:"capabilities"`
	}
	mcp.AddTool(s.mcpServer,
		&mcp.Tool{
			Name: "host_capabilities",
			Description: "Report which tools each configured host supports based on its allowlist. " +
				"For each conditional tool (docker_ps, processes, etc.) the response indicates whether " +
				"the host's allowlist permits the underlying command. Use this for onboarding (\"what " +
				"can I do on this host?\") or to verify allowlist coverage before assuming a tool will work.",
		},
		func(ctx context.Context, req *mcp.CallToolRequest, in Input) (*mcp.CallToolResult, any, error) {
			catalog := conditionalToolCatalog()
			// Stable, alphabetical tool order in the per-host response.
			sort.Slice(catalog, func(i, j int) bool { return catalog[i].Name < catalog[j].Name })

			buildReport := func(name string) (hostReport, bool) {
				h, ok := s.config.Hosts[name]
				if !ok {
					return hostReport{}, false
				}
				caps := make([]capability, 0, len(catalog)+len(alwaysOnTools))
				for _, t := range alwaysOnTools {
					caps = append(caps, capability{Tool: t, AlwaysOn: true, Available: true})
				}
				available := len(alwaysOnTools)
				for _, t := range catalog {
					ok := s.hostAllowsPrefix(name, t.Prefix)
					if ok {
						available++
					}
					caps = append(caps, capability{
						Tool:           t.Name,
						RequiredPrefix: t.Prefix,
						Available:      ok,
					})
				}
				return hostReport{
					Host:           name,
					Address:        h.Address,
					AllowlistSize:  len(h.AllowedCommands),
					AvailableCount: available,
					Capabilities:   caps,
				}, true
			}

			if in.Host != "" {
				r, ok := buildReport(in.Host)
				if !ok {
					return errResult("unknown host " + in.Host + " (configured: " + jsonResult(s.config.HostNames()) + ")"), nil, nil
				}
				return textResult(jsonResult(r)), nil, nil
			}

			names := s.config.HostNames()
			sort.Strings(names)
			reports := make([]hostReport, 0, len(names))
			for _, name := range names {
				r, _ := buildReport(name)
				reports = append(reports, r)
			}
			return textResult(jsonResult(map[string]any{"hosts": reports})), nil, nil
		},
	)
}
