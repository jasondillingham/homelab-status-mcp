package mcp

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jasondillingham/homelab-status-mcp/internal/audit"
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
