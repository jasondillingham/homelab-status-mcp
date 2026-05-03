package main

import (
	"context"
	"flag"
	"fmt"
	"os"

	"github.com/jasondillingham/homelab-status-mcp/internal/audit"
	"github.com/jasondillingham/homelab-status-mcp/internal/config"
	"github.com/jasondillingham/homelab-status-mcp/internal/mcp"
)

var configPath = flag.String("config", "", "path to hosts.yaml (default: ~/.config/homelab-status-mcp/hosts.yaml)")

func main() {
	flag.Parse()

	cfg, err := config.Load(*configPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "config error: %v\n", err)
		os.Exit(1)
	}

	maxSize := cfg.AuditLogMaxSizeMB * 1024 * 1024
	auditLog, err := audit.New(cfg.AuditLogPath, maxSize, cfg.AuditLogMaxFiles)
	if err != nil {
		fmt.Fprintf(os.Stderr, "audit log error: %v\n", err)
		os.Exit(1)
	}
	defer auditLog.Close()

	server := mcp.NewServer(cfg, auditLog)

	// Error on shutdown is expected — MCP clients send SIGKILL without graceful shutdown.
	_ = server.Run(context.Background())
}
