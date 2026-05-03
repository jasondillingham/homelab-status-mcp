package mcp

import (
	"context"
	"log"

	"github.com/jasondillingham/homelab-status-mcp/internal/audit"
	"github.com/jasondillingham/homelab-status-mcp/internal/config"
	"github.com/jasondillingham/homelab-status-mcp/internal/ssh"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type Server struct {
	mcpServer *mcp.Server
	config    *config.Config
	ssh       *ssh.Client
	audit     *audit.Logger
}

func NewServer(cfg *config.Config, auditLog *audit.Logger) *Server {
	s := &Server{
		config: cfg,
		ssh:    ssh.New(cfg.Hosts, cfg.KnownHostsPath),
		audit:  auditLog,
	}
	s.mcpServer = mcp.NewServer(
		&mcp.Implementation{
			Name:    "homelab-status-mcp",
			Version: "0.1.0",
		},
		nil,
	)
	s.registerTools()
	return s
}

func (s *Server) Run(ctx context.Context) error {
	transport := &mcp.StdioTransport{}
	return s.mcpServer.Run(ctx, transport)
}

// conditionalTool describes a tool whose registration is gated on at least
// one host's allowlist permitting its underlying command prefix.
type conditionalTool struct {
	Name   string
	Prefix string
}

// AlwaysOnToolNames returns the always-on tool names. Exported so cmd/
// can print the catalog without reaching into private state.
func AlwaysOnToolNames() []string {
	out := make([]string, len(alwaysOnTools))
	copy(out, alwaysOnTools)
	return out
}

// ConditionalTool is the public shape of one conditional-tool entry, mirror
// of the package-private conditionalTool type. Used by cmd/ for --list-tools.
type ConditionalTool struct {
	Name   string
	Prefix string
}

// ConditionalToolList returns the conditional tool catalog. Exported so
// cmd/ can print it without reaching into private state.
func ConditionalToolList() []ConditionalTool {
	cat := conditionalToolCatalog()
	out := make([]ConditionalTool, len(cat))
	for i, t := range cat {
		out[i] = ConditionalTool{Name: t.Name, Prefix: t.Prefix}
	}
	return out
}

// conditionalToolCatalog is the source of truth for which optional tools
// exist and what command prefix each requires. Both registerTools (boot-time
// gating) and host_capabilities (introspection) read from it.
func conditionalToolCatalog() []conditionalTool {
	return []conditionalTool{
		{"docker_ps", "docker ps"},
		{"docker_logs", "docker logs"},
		{"systemctl_status", "systemctl status"},
		{"failed_services", "systemctl list-units"},
		{"journalctl_tail", "journalctl -u"},
		{"ports", "ss -tlnp"},
		{"processes", "ps -eo"},
		{"disk_health", "smartctl -H"},
		{"wg_peers", "wg show"},
		{"ip_addresses", "ip a"},
		{"tailscale_peers", "tailscale status"},
		{"network_routes", "ip route"},
		{"mount_points", "mount"},
		{"apt_updates", "apt list"},
		{"reboot_required", "cat /var/run/reboot-required"},
		{"zfs_pools", "zpool status"},
	}
}

func (s *Server) registerTools() {
	// Always-on tools: they either work everywhere or tolerate per-probe
	// failures gracefully (summary/host_status fan out to several commands
	// and degrade the per-host result rather than refusing to run).
	s.registerSummary()
	s.registerHostStatus()
	s.registerHosts()
	s.registerHostCapabilities()
	// kuma_status doesn't use SSH at all — it talks to an HTTP endpoint
	// the user names per-call. Always available; tool handles bad inputs.
	s.registerKumaStatus()
	// synology_volumes / synology_system bypass SSH (talk DSM API). Read
	// creds from SYNOLOGY_* env vars rather than tool inputs to keep them
	// out of the conversation transcript.
	s.registerSynologyVolumes()
	s.registerSynologySystem()
	// cloudflare_* tools bypass SSH too — talk the Cloudflare REST API
	// using a scoped API token from CLOUDFLARE_API_TOKEN env var. Pages
	// and tunnels additionally need an account scope; account_id auto-
	// resolves from CLOUDFLARE_ACCOUNT_ID or by listing accounts.
	s.registerCloudflareZones()
	s.registerCloudflarePages()
	s.registerCloudflareTunnels()
	s.registerCloudflareDNSRecords()
	s.registerCloudflarePagesDeployments()
	// ssl_certs is also non-SSH — dials TLS endpoints directly.
	s.registerSSLCerts()
	// home_assistant_* read entity states / history from an HA instance.
	// Reads HOME_ASSISTANT_URL / HOME_ASSISTANT_TOKEN env vars.
	s.registerHomeAssistantStates()
	s.registerHomeAssistantHistory()
	// tailscale_devices reads the Tailscale REST API for full tailnet
	// visibility (devices the MCP host can't SSH to).
	s.registerTailscaleDevices()

	// Conditional tools: register only when at least one configured host has
	// the underlying command in its allowlist. Skipping unsupported tools
	// keeps the surface honest — Claude won't try to call a tool that's
	// guaranteed to fail. Per-call pre-flight in each handler still rejects
	// cross-host mismatches (host A allows it, host B doesn't).
	registers := s.conditionalRegisters()
	for _, t := range conditionalToolCatalog() {
		fn, ok := registers[t.Name]
		if !ok {
			// Boot-time failure beats a silent mis-registration. The catalog
			// and registers map are both code in this package, so a missing
			// entry is a programmer error caught by TestConditionalRegisters
			// CatalogParity — but we keep this guard in case the test was
			// skipped.
			log.Fatalf("homelab-mcp: catalog tool %q has no entry in conditionalRegisters() — fix server.go", t.Name)
		}
		if s.anyHostAllowsPrefix(t.Prefix) {
			fn()
		} else {
			log.Printf("homelab-mcp: skipping tool %q — no configured host has %q in its allowlist", t.Name, t.Prefix)
		}
	}
}

// conditionalRegisters returns the name→register-function map for every
// conditional tool. Extracted from registerTools so the consistency test
// can verify it's in sync with conditionalToolCatalog without booting the
// MCP server.
func (s *Server) conditionalRegisters() map[string]func() {
	return map[string]func(){
		"docker_ps":        s.registerDockerPS,
		"docker_logs":      s.registerDockerLogs,
		"systemctl_status": s.registerSystemctlStatus,
		"failed_services":  s.registerFailedServices,
		"journalctl_tail":  s.registerJournalctlTail,
		"ports":            s.registerPorts,
		"processes":        s.registerProcesses,
		"disk_health":      s.registerDiskHealth,
		"wg_peers":         s.registerWGPeers,
		"ip_addresses":     s.registerIPAddresses,
		"tailscale_peers":  s.registerTailscalePeers,
		"network_routes":   s.registerNetworkRoutes,
		"mount_points":     s.registerMountPoints,
		"apt_updates":      s.registerAptUpdates,
		"reboot_required":  s.registerRebootRequired,
		"zfs_pools":        s.registerZFSPools,
	}
}

func errResult(msg string) *mcp.CallToolResult {
	return &mcp.CallToolResult{
		IsError: true,
		Content: []mcp.Content{&mcp.TextContent{Text: msg}},
	}
}

func textResult(text string) *mcp.CallToolResult {
	return &mcp.CallToolResult{
		Content: []mcp.Content{&mcp.TextContent{Text: text}},
	}
}
