package mcp

import (
	"context"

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
	s.registerSummary()
	s.registerHostStatus()
	s.registerDockerPS()
	s.registerDockerLogs()
	s.registerSystemctlStatus()
	s.registerJournalctlTail()
	s.registerPorts()
	s.registerProcesses()
	s.registerDiskHealth()
	s.registerHosts()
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
