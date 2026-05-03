package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"sort"

	"github.com/jasondillingham/homelab-status-mcp/internal/audit"
	"github.com/jasondillingham/homelab-status-mcp/internal/config"
	"github.com/jasondillingham/homelab-status-mcp/internal/mcp"
)

// Version is overridable at build time via -ldflags="-X main.Version=v0.6.1".
// Default "dev" makes it obvious when someone's running an unstamped build.
var Version = "dev"

var (
	configPath = flag.String("config", "", "path to hosts.yaml (default: ~/.config/homelab-status-mcp/hosts.yaml)")
	listTools  = flag.Bool("list-tools", false, "print the tool catalog and exit (does not connect to MCP)")
	showVersion = flag.Bool("version", false, "print the binary version and exit")
)

func main() {
	flag.Parse()

	if *showVersion {
		fmt.Println("homelab-status-mcp", Version)
		return
	}

	if *listTools {
		printToolCatalog()
		return
	}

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

// printToolCatalog dumps the always-on tools and the conditional-tool
// catalog (with their required allowlist prefixes) to stdout. Useful for
// verifying which tools a fresh install has registered without spinning up
// an MCP client.
func printToolCatalog() {
	fmt.Println("homelab-status-mcp", Version)
	fmt.Println()

	always := append([]string{}, mcp.AlwaysOnToolNames()...)
	sort.Strings(always)
	fmt.Printf("Always-on tools (%d):\n", len(always))
	for _, name := range always {
		fmt.Printf("  - %s\n", name)
	}

	conditional := mcp.ConditionalToolList()
	sort.Slice(conditional, func(i, j int) bool { return conditional[i].Name < conditional[j].Name })
	fmt.Printf("\nConditional tools (%d) — registered only when at least one host's allowlist contains the prefix:\n", len(conditional))
	for _, c := range conditional {
		fmt.Printf("  - %-20s requires %q\n", c.Name, c.Prefix)
	}
}
