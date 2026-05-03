package mcp

import (
	"context"
	"fmt"
	"strings"

	"github.com/jasondillingham/homelab-status-mcp/internal/parsers"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func (s *Server) registerPorts() {
	type Input struct {
		Host string `json:"host" jsonschema:"Host alias from config (required)"`
	}
	mcp.AddTool(s.mcpServer,
		&mcp.Tool{
			Name:        "ports",
			Description: "List TCP listening sockets on a host (ss -tlnp). Returns address, port, and the process name where available.",
		},
		func(ctx context.Context, req *mcp.CallToolRequest, in Input) (*mcp.CallToolResult, any, error) {
			if in.Host == "" {
				return errResult("host is required"), nil, nil
			}
			if res := s.assertHostAllowsPrefix(in.Host, "ports", "ss -tlnp"); res != nil {
				return res, nil, nil
			}
			out, err := s.runOnHost(ctx, in.Host, "ports", "ss -tlnp")
			if err != nil {
				return errResult(err.Error()), nil, nil
			}
			listeners := parsers.Listeners(out)
			return textResult(jsonResult(map[string]any{
				"host":      in.Host,
				"count":     len(listeners),
				"listeners": listeners,
			})), nil, nil
		},
	)
}

func (s *Server) registerProcesses() {
	type Input struct {
		Host string `json:"host" jsonschema:"Host alias from config (required)"`
		By   string `json:"by,omitempty" jsonschema:"Sort key — 'cpu' or 'memory' (default cpu)"`
		Top  int    `json:"top,omitempty" jsonschema:"How many rows to return (default 10, max 50)"`
	}
	mcp.AddTool(s.mcpServer,
		&mcp.Tool{
			Name:        "processes",
			Description: "Top N processes on a host, sorted by CPU or memory.",
		},
		func(ctx context.Context, req *mcp.CallToolRequest, in Input) (*mcp.CallToolResult, any, error) {
			if in.Host == "" {
				return errResult("host is required"), nil, nil
			}
			if res := s.assertHostAllowsPrefix(in.Host, "processes", "ps -eo"); res != nil {
				return res, nil, nil
			}
			by := strings.ToLower(in.By)
			if by == "" {
				by = "cpu"
			}
			if by != "cpu" && by != "memory" {
				return errResult("by must be 'cpu' or 'memory'"), nil, nil
			}
			top := in.Top
			if top == 0 {
				top = 10
			}
			if top < 1 || top > 50 {
				return errResult("top must be between 1 and 50"), nil, nil
			}
			sortKey := "-pcpu"
			if by == "memory" {
				sortKey = "-pmem"
			}
			cmd := fmt.Sprintf("ps -eo pid,user,pcpu,pmem,rss,comm --sort=%s", sortKey)
			out, err := s.runOnHost(ctx, in.Host, "processes", cmd)
			if err != nil {
				return errResult(err.Error()), nil, nil
			}
			rows := parsers.Processes(out)
			if len(rows) > top {
				rows = rows[:top]
			}
			return textResult(jsonResult(map[string]any{
				"host":      in.Host,
				"sorted_by": by,
				"top":       top,
				"processes": rows,
			})), nil, nil
		},
	)
}

func (s *Server) registerMountPoints() {
	type Input struct {
		Host string `json:"host" jsonschema:"Host alias from config (required)"`
	}
	mcp.AddTool(s.mcpServer,
		&mcp.Tool{
			Name: "mount_points",
			Description: "List filesystem mounts on a host. Parses `mount` output into structured " +
				"per-mount JSON: source, target, fstype, options (parsed list), plus derived flags " +
				"(read_only, remote — true for nfs/cifs/sshfs/fuse). Useful for answering 'is my NAS " +
				"mount writable?' or 'what fuse filesystems are mounted?'",
		},
		func(ctx context.Context, req *mcp.CallToolRequest, in Input) (*mcp.CallToolResult, any, error) {
			if in.Host == "" {
				return errResult("host is required"), nil, nil
			}
			if res := s.assertHostAllowsPrefix(in.Host, "mount_points", "mount"); res != nil {
				return res, nil, nil
			}
			out, err := s.runOnHost(ctx, in.Host, "mount_points", "mount")
			if err != nil {
				return errResult(err.Error()), nil, nil
			}
			mounts := parsers.MountPoints(out)
			remoteCount := 0
			for _, m := range mounts {
				if m.IsRemote {
					remoteCount++
				}
			}
			return textResult(jsonResult(map[string]any{
				"host":         in.Host,
				"mount_count":  len(mounts),
				"remote_count": remoteCount,
				"mounts":       mounts,
			})), nil, nil
		},
	)
}

func (s *Server) registerDiskHealth() {
	type Input struct {
		Host   string `json:"host" jsonschema:"Host alias from config (required)"`
		Device string `json:"device" jsonschema:"Block device path — e.g. /dev/sda, /dev/nvme0n1. Required. Run lsblk -d on the host to list available devices."`
	}
	mcp.AddTool(s.mcpServer,
		&mcp.Tool{
			Name:        "disk_health",
			Description: "Run `smartctl -H` on a block device to read SMART health status. Requires `smartmontools` on the host.",
		},
		func(ctx context.Context, req *mcp.CallToolRequest, in Input) (*mcp.CallToolResult, any, error) {
			if in.Host == "" {
				return errResult("host is required"), nil, nil
			}
			if res := s.assertHostAllowsPrefix(in.Host, "disk_health", "smartctl -H"); res != nil {
				return res, nil, nil
			}
			device := strings.TrimSpace(in.Device)
			if err := validateDevicePath(device); err != nil {
				return errResult(err.Error()), nil, nil
			}
			cmd := fmt.Sprintf("smartctl -H %s", device)
			out, err := s.runOnHost(ctx, in.Host, "disk_health", cmd)
			if err != nil {
				return errResult(err.Error()), nil, nil
			}
			return textResult(out), nil, nil
		},
	)
}
