package mcp

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jasondillingham/homelab-status-mcp/internal/parsers"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func (s *Server) registerAptUpdates() {
	type Input struct {
		Host string `json:"host" jsonschema:"Host alias from config (required)"`
	}
	mcp.AddTool(s.mcpServer,
		&mcp.Tool{
			Name: "apt_updates",
			Description: "List available apt package updates on a host. Parses `apt list --upgradable` into " +
				"per-package JSON: package name, new version, current version, repository, and a security flag " +
				"(true if the repo string contains -security). Top-level summary breaks out total / security " +
				"counts so you can scan 'how out of date is this host?' in one tool call.",
		},
		func(ctx context.Context, req *mcp.CallToolRequest, in Input) (*mcp.CallToolResult, any, error) {
			if in.Host == "" {
				return errResult("host is required"), nil, nil
			}
			if res := s.assertHostAllowsPrefix(in.Host, "apt_updates", "apt list"); res != nil {
				return res, nil, nil
			}
			out, err := s.runOnHost(ctx, in.Host, "apt_updates", "apt list --upgradable")
			if err != nil {
				return errResult(err.Error()), nil, nil
			}
			updates := parsers.AptUpdates(out)
			securityCount := 0
			for _, u := range updates {
				if u.IsSecurity {
					securityCount++
				}
			}
			return textResult(jsonResult(map[string]any{
				"host":           in.Host,
				"update_count":   len(updates),
				"security_count": securityCount,
				"updates":        updates,
			})), nil, nil
		},
	)
}

func (s *Server) registerRebootRequired() {
	type Input struct {
		Host string `json:"host" jsonschema:"Host alias from config (required)"`
	}
	mcp.AddTool(s.mcpServer,
		&mcp.Tool{
			Name: "reboot_required",
			Description: "Check whether a host needs a reboot to finish applying updates. Tests for " +
				"/var/run/reboot-required (Debian/Ubuntu convention) and reads /var/run/reboot-required.pkgs " +
				"if present to list which packages triggered the requirement. Returns required: true/false.",
		},
		func(ctx context.Context, req *mcp.CallToolRequest, in Input) (*mcp.CallToolResult, any, error) {
			if in.Host == "" {
				return errResult("host is required"), nil, nil
			}
			if res := s.assertHostAllowsPrefix(in.Host, "reboot_required", "cat /var/run/reboot-required"); res != nil {
				return res, nil, nil
			}
			// File *existence* is the signal on Debian/Ubuntu; the file is
			// often empty. cat exits 0 if present, exit 1 if absent. We need
			// to distinguish "file absent" (exit 1, normal "no reboot needed"
			// case) from "SSH dial failed" (transport error, surface to user)
			// — without that distinction a flaky SSH connection silently
			// reports "reboot not required" which is dangerously misleading.
			out, err := s.runOnHost(ctx, in.Host, "reboot_required", "cat /var/run/reboot-required")
			var exitErr *ExitError
			required := false
			switch {
			case err == nil:
				required = true
			case errors.As(err, &exitErr):
				// remote command ran cleanly, just exited non-zero → file missing
				required = false
			default:
				// transport / dial / ctx error — operator can't tell what's true
				return errResult(fmt.Sprintf("could not check reboot status on %s: %v", in.Host, err)), nil, nil
			}

			result := map[string]any{
				"host":             in.Host,
				"required":         required,
				"required_message": strings.TrimSpace(out),
			}

			// If required, try to read the package list too. Best-effort —
			// some installs have the marker file but not the .pkgs file.
			if required {
				if pkgsOut, perr := s.runOnHost(ctx, in.Host, "reboot_required", "cat /var/run/reboot-required.pkgs"); perr == nil {
					var pkgs []string
					for _, line := range strings.Split(pkgsOut, "\n") {
						p := strings.TrimSpace(line)
						if p != "" {
							pkgs = append(pkgs, p)
						}
					}
					result["triggering_packages"] = pkgs
				}
			}

			return textResult(jsonResult(result)), nil, nil
		},
	)
}

func (s *Server) registerZFSPools() {
	type Input struct {
		Host string `json:"host" jsonschema:"Host alias from config (required)"`
	}
	mcp.AddTool(s.mcpServer,
		&mcp.Tool{
			Name: "zfs_pools",
			Description: "Report ZFS pool health on a host. Parses `zpool status` into structured per-pool " +
				"JSON: name, state (ONLINE/DEGRADED/FAULTED/etc), status/action notes, scrub state, error " +
				"counts, vdev tree with READ/WRITE/CKSUM error counts. Critical for any homelab using ZFS — " +
				"silent corruption is the worst-case outcome and zpool status is how you catch it.",
		},
		func(ctx context.Context, req *mcp.CallToolRequest, in Input) (*mcp.CallToolResult, any, error) {
			if in.Host == "" {
				return errResult("host is required"), nil, nil
			}
			if res := s.assertHostAllowsPrefix(in.Host, "zfs_pools", "zpool status"); res != nil {
				return res, nil, nil
			}
			out, err := s.runOnHost(ctx, in.Host, "zfs_pools", "zpool status")
			if err != nil {
				return errResult(err.Error()), nil, nil
			}
			pools := parsers.ZFSPools(out)
			degradedCount := 0
			for _, p := range pools {
				if p.State != "" && p.State != "ONLINE" {
					degradedCount++
				}
			}
			return textResult(jsonResult(map[string]any{
				"host":           in.Host,
				"pool_count":     len(pools),
				"degraded_count": degradedCount,
				"pools":          pools,
			})), nil, nil
		},
	)
}
