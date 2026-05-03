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
		ssh:    ssh.New(cfg.Hosts),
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

func (s *Server) registerTools() {
	// Always-on tools: they either work everywhere or tolerate per-probe
	// failures gracefully (summary/host_status fan out to several commands
	// and degrade the per-host result rather than refusing to run).
	s.registerSummary()
	s.registerHostStatus()
	s.registerHosts()

	// Conditional tools: register only when at least one configured host has
	// the underlying command in its allowlist. Skipping unsupported tools
	// keeps the surface honest — Claude won't try to call a tool that's
	// guaranteed to fail. Per-call pre-flight in each handler still rejects
	// cross-host mismatches (host A allows it, host B doesn't).
	conditionals := []struct {
		name     string
		prefix   string
		register func()
	}{
		{"docker_ps", "docker ps", s.registerDockerPS},
		{"docker_logs", "docker logs", s.registerDockerLogs},
		{"systemctl_status", "systemctl status", s.registerSystemctlStatus},
		{"journalctl_tail", "journalctl -u", s.registerJournalctlTail},
		{"ports", "ss -tlnp", s.registerPorts},
		{"processes", "ps -eo", s.registerProcesses},
		{"disk_health", "smartctl -H", s.registerDiskHealth},
	}
	for _, t := range conditionals {
		if s.anyHostAllowsPrefix(t.prefix) {
			t.register()
		} else {
			log.Printf("homelab-mcp: skipping tool %q — no configured host has %q in its allowlist", t.name, t.prefix)
		}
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
