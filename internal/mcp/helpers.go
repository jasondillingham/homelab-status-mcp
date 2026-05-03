package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/jasondillingham/homelab-status-mcp/internal/audit"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// runOnHost wraps s.ssh.Run with audit logging. Tools should call this instead
// of s.ssh.Run directly so every invocation lands in the audit log.
func (s *Server) runOnHost(ctx context.Context, hostName, toolName, command string) (string, error) {
	r, err := s.ssh.Run(ctx, hostName, command)

	entry := audit.Entry{
		Host:    hostName,
		Tool:    toolName,
		Command: command,
	}
	if r != nil {
		entry.ExitCode = r.ExitCode
		entry.BytesOut = len(r.Stdout)
		entry.BytesErr = len(r.Stderr)
		entry.Duration = r.Duration.String()
	}
	if err != nil {
		entry.Error = err.Error()
		s.audit.Write(entry)
		return "", err
	}
	s.audit.Write(entry)
	if r.ExitCode != 0 {
		return r.CombinedOutput(), fmt.Errorf("%s on %s exited %d: %s",
			command, hostName, r.ExitCode, r.Stderr)
	}
	return r.Stdout, nil
}

func jsonResult(v any) string {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return fmt.Sprintf("error marshaling result: %v", err)
	}
	return string(data)
}

// hostAllowsPrefix reports whether the named host's allowlist permits
// commands starting with `prefix` (followed by end-of-string or a space).
// Mirrors the prefix-match semantics enforced inside ssh.checkAllowlist so
// tools can pre-flight cheaply before paying the SSH dial cost.
func (s *Server) hostAllowsPrefix(hostName, prefix string) bool {
	h, ok := s.config.Hosts[hostName]
	if !ok {
		return false
	}
	for _, allowed := range h.AllowedCommands {
		if allowed == prefix || strings.HasPrefix(prefix, allowed+" ") {
			return true
		}
	}
	return false
}

// anyHostAllowsPrefix reports whether any configured host has `prefix` in
// its allowlist. Used at boot to decide which optional tools to register.
func (s *Server) anyHostAllowsPrefix(prefix string) bool {
	for hostName := range s.config.Hosts {
		if s.hostAllowsPrefix(hostName, prefix) {
			return true
		}
	}
	return false
}

// assertHostAllowsPrefix returns nil if the host's allowlist permits the
// prefix, or a ready-to-return errResult. Lets each tool handler fail fast
// with a clear, allowlist-aware message before sending the SSH command.
func (s *Server) assertHostAllowsPrefix(hostName, toolName, prefix string) *sdk.CallToolResult {
	h, ok := s.config.Hosts[hostName]
	if !ok {
		return errResult(fmt.Sprintf("unknown host %q (configured: %v)", hostName, s.config.HostNames()))
	}
	if !s.hostAllowsPrefix(hostName, prefix) {
		return errResult(fmt.Sprintf("%s requires %q in the host's allowlist, but %q's allowlist is: %v",
			toolName, prefix, hostName, h.AllowedCommands))
	}
	return nil
}
