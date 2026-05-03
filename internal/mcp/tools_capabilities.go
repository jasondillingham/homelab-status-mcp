package mcp

import (
	"context"
	"sort"
	"strings"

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
	"kuma_status",
	"synology_volumes",
	"synology_system",
	"cloudflare_zones",
	"cloudflare_pages",
	"cloudflare_tunnels",
	"cloudflare_dns_records",
	"cloudflare_pages_deployments",
	"ssl_certs",
	"home_assistant_states",
	"home_assistant_history",
	"tailscale_devices",
}

func (s *Server) registerHostCapabilities() {
	type Input struct {
		Host          string `json:"host,omitempty" jsonschema:"Specific host alias to report on (omit to report all configured hosts)"`
		ProbeBinaries bool   `json:"probe_binaries,omitempty" jsonschema:"If true, run 'command -v <bin>' on each tool's underlying binary to verify it's actually installed (not just allowlisted). Adds one SSH probe per unique binary. Requires 'command -v' in the host's allowlist."`
	}
	type capability struct {
		Tool           string `json:"tool"`
		AlwaysOn       bool   `json:"always_on,omitempty"`
		RequiredPrefix string `json:"required_prefix,omitempty"`
		Available      bool   `json:"available"`
		BinaryPresent  *bool  `json:"binary_present,omitempty"`
	}
	type hostReport struct {
		Host           string       `json:"host"`
		Address        string       `json:"address"`
		AllowlistSize  int          `json:"allowlist_size"`
		AvailableCount int          `json:"available_tool_count"`
		Capabilities   []capability `json:"capabilities"`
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

			buildReport := func(name string) (hostReport, error) {
				h, ok := s.config.Hosts[name]
				if !ok {
					return hostReport{}, nil
				}

				// If asked to probe binaries, verify the host can run
				// `command -v` and pre-fetch presence for each unique binary.
				var binaryPresence map[string]bool
				if in.ProbeBinaries {
					if !s.hostAllowsPrefix(name, "command -v") {
						return hostReport{}, &probeAllowlistError{host: name}
					}
					unique := map[string]struct{}{}
					for _, t := range catalog {
						bin := strings.Fields(t.Prefix)[0]
						unique[bin] = struct{}{}
					}
					binaryPresence = make(map[string]bool, len(unique))
					for bin := range unique {
						out, err := s.runOnHost(ctx, name, "host_capabilities", "command -v "+bin)
						// `command -v` exits 0 + prints the path when present,
						// non-zero with empty output when missing.
						binaryPresence[bin] = err == nil && strings.TrimSpace(out) != ""
					}
				}

				caps := make([]capability, 0, len(catalog)+len(alwaysOnTools))
				for _, t := range alwaysOnTools {
					caps = append(caps, capability{Tool: t, AlwaysOn: true, Available: true})
				}
				available := len(alwaysOnTools)
				for _, t := range catalog {
					allowOK := s.hostAllowsPrefix(name, t.Prefix)
					if allowOK {
						available++
					}
					c := capability{
						Tool:           t.Name,
						RequiredPrefix: t.Prefix,
						Available:      allowOK,
					}
					if in.ProbeBinaries {
						bin := strings.Fields(t.Prefix)[0]
						present := binaryPresence[bin]
						c.BinaryPresent = &present
					}
					caps = append(caps, c)
				}
				return hostReport{
					Host:           name,
					Address:        h.Address,
					AllowlistSize:  len(h.AllowedCommands),
					AvailableCount: available,
					Capabilities:   caps,
				}, nil
			}

			if in.Host != "" {
				if _, exists := s.config.Hosts[in.Host]; !exists {
					return errResult("unknown host " + in.Host + " (configured: " + jsonResult(s.config.HostNames()) + ")"), nil, nil
				}
				r, err := buildReport(in.Host)
				if err != nil {
					return errResult(err.Error()), nil, nil
				}
				return textResult(jsonResult(r)), nil, nil
			}

			names := s.config.HostNames()
			sort.Strings(names)
			reports := make([]hostReport, 0, len(names))
			for _, name := range names {
				r, err := buildReport(name)
				if err != nil {
					return errResult(err.Error()), nil, nil
				}
				reports = append(reports, r)
			}
			return textResult(jsonResult(map[string]any{"hosts": reports})), nil, nil
		},
	)
}

// probeAllowlistError is returned when probe_binaries is requested but the
// host's allowlist doesn't include `command -v`. Surfaces the exact fix the
// user needs to make.
type probeAllowlistError struct {
	host string
}

func (e *probeAllowlistError) Error() string {
	return "probe_binaries=true requires `command -v` in the allowlist for host \"" + e.host + "\". Add a `- command -v` line to that host's allowed_commands in your hosts.yaml."
}
