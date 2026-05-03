package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/jasondillingham/homelab-status-mcp/internal/audit"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// ExitError is returned by runOnHost when the SSH transport worked but the
// remote command exited non-zero. Distinguishing this from a transport
// failure (dial timeout, auth, ctx cancel) lets callers like reboot_required
// silently treat exit-code failures as "expected absence of state" while
// still surfacing real transport errors to the user.
//
// Use errors.As to detect:
//
//	var exitErr *ExitError
//	if errors.As(err, &exitErr) {
//	    // remote command ran but exited non-zero
//	}
//
// The Error() string preserves the historical format ("X on host exited N: stderr")
// so callers that only display the error see no change.
type ExitError struct {
	Host     string
	Command  string
	ExitCode int
	Stderr   string
}

func (e *ExitError) Error() string {
	return fmt.Sprintf("%s on %s exited %d: %s", e.Command, e.Host, e.ExitCode, e.Stderr)
}

// runOnHost wraps s.ssh.Run with audit logging. Tools should call this instead
// of s.ssh.Run directly so every invocation lands in the audit log.
//
// Returns:
//   - (stdout, nil) on success
//   - (combined-output, *ExitError) when the remote command ran but exited non-zero
//   - ("", err) for transport errors (dial, auth, host-key, ctx cancel)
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
		return r.CombinedOutput(), &ExitError{
			Host:     hostName,
			Command:  command,
			ExitCode: r.ExitCode,
			Stderr:   r.Stderr,
		}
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
