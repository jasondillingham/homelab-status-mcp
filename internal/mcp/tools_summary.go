package mcp

import (
	"context"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/jasondillingham/homelab-status-mcp/internal/parsers"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type hostSummary struct {
	Host        string  `json:"host"`
	Address     string  `json:"address"`
	OK          bool    `json:"ok"`
	Error       string  `json:"error,omitempty"`
	UptimePretty string `json:"uptime,omitempty"`
	Load1m      float64 `json:"load_1m,omitempty"`
	Load5m      float64 `json:"load_5m,omitempty"`
	Load15m     float64 `json:"load_15m,omitempty"`
	MemTotalGB  float64 `json:"mem_total_gb,omitempty"`
	MemUsedPct  float64 `json:"mem_used_pct,omitempty"`
	RootFreeGB  float64 `json:"root_free_gb,omitempty"`
	RootUsedPct float64 `json:"root_used_pct,omitempty"`
	// ProbeMs is the wall-clock time (ms) the four probes for this host
	// took. Useful for spotting slow links or overloaded hosts at a glance
	// — if one host is at 1500ms while others are at 150ms, that one is
	// flaky or under load.
	ProbeMs int64 `json:"probe_ms"`
}

func (s *Server) registerSummary() {
	type Input struct{}
	mcp.AddTool(s.mcpServer,
		&mcp.Tool{
			Name: "summary",
			Description: "One-shot health overview across every configured host. " +
				"Returns uptime, load average, memory utilization, and root-volume free space. " +
				"Hosts probed in parallel; per-host failures don't block the others.",
		},
		func(ctx context.Context, req *mcp.CallToolRequest, in Input) (*mcp.CallToolResult, any, error) {
			results := make([]hostSummary, 0, len(s.config.Hosts))
			var mu sync.Mutex
			var wg sync.WaitGroup

			for name, host := range s.config.Hosts {
				wg.Add(1)
				go func(name, address string) {
					defer wg.Done()
					summ := s.singleHostSummary(ctx, name)
					summ.Address = address
					mu.Lock()
					results = append(results, summ)
					mu.Unlock()
				}(name, host.Address)
			}
			wg.Wait()

			sort.Slice(results, func(i, j int) bool { return results[i].Host < results[j].Host })

			return textResult(jsonResult(map[string]any{
				"summary": results,
				"hosts":   len(results),
			})), nil, nil
		},
	)
}

func (s *Server) singleHostSummary(ctx context.Context, host string) hostSummary {
	summ := hostSummary{Host: host, OK: true}
	start := time.Now()
	defer func() {
		summ.ProbeMs = time.Since(start).Milliseconds()
	}()

	uptimeOut, err := s.runOnHost(ctx, host, "summary", "uptime")
	if err != nil {
		summ.OK = false
		summ.Error = err.Error()
		return summ
	}
	if a, b, c, ok := parsers.LoadAvg(uptimeOut); ok {
		summ.Load1m, summ.Load5m, summ.Load15m = a, b, c
	}

	uptimePOut, err := s.runOnHost(ctx, host, "summary", "uptime -p")
	if err == nil {
		summ.UptimePretty = parsers.UptimePretty(uptimePOut)
	}

	freeOut, err := s.runOnHost(ctx, host, "summary", "free -b")
	if err == nil {
		total, used, _ := parsers.FreeBytes(freeOut)
		if total > 0 {
			summ.MemTotalGB = float64(total) / (1024 * 1024 * 1024)
			summ.MemUsedPct = float64(used) / float64(total) * 100
		}
	}

	dfOut, err := s.runOnHost(ctx, host, "summary", "df -PB1")
	if err == nil {
		mounts := parsers.DiskUsage(dfOut)
		for _, m := range mounts {
			if m.MountedOn == "/" {
				summ.RootFreeGB = float64(m.Available) / (1024 * 1024 * 1024)
				summ.RootUsedPct = m.UsePercent
				break
			}
		}
	}
	return summ
}

func (s *Server) registerHostStatus() {
	type Input struct {
		Host string `json:"host" jsonschema:"Host alias from config (required)"`
	}
	mcp.AddTool(s.mcpServer,
		&mcp.Tool{
			Name:        "host_status",
			Description: "Detailed status for one host: uptime, load, memory, all disk mounts. Per-probe failures (e.g. df not installed) are recorded under the `_errors` map rather than silently dropping fields, so the caller can tell 'data missing' from 'probe failed'.",
		},
		func(ctx context.Context, req *mcp.CallToolRequest, in Input) (*mcp.CallToolResult, any, error) {
			if in.Host == "" {
				return errResult("host is required"), nil, nil
			}
			if _, ok := s.config.Hosts[in.Host]; !ok {
				return errResult(fmt.Sprintf("unknown host %q (configured: %v)", in.Host, s.config.HostNames())), nil, nil
			}

			detail := map[string]any{"host": in.Host}
			probeErrors := map[string]string{}

			if out, err := s.runOnHost(ctx, in.Host, "host_status", "uptime -p"); err == nil {
				detail["uptime_pretty"] = parsers.UptimePretty(out)
			} else {
				probeErrors["uptime_pretty"] = err.Error()
			}
			if out, err := s.runOnHost(ctx, in.Host, "host_status", "uptime"); err == nil {
				if a, b, c, ok := parsers.LoadAvg(out); ok {
					detail["load"] = map[string]float64{"1m": a, "5m": b, "15m": c}
				} else {
					probeErrors["load"] = "uptime succeeded but load average not parseable"
				}
			} else {
				probeErrors["load"] = err.Error()
			}
			if out, err := s.runOnHost(ctx, in.Host, "host_status", "free -b"); err == nil {
				total, used, free := parsers.FreeBytes(out)
				detail["memory_bytes"] = map[string]int64{"total": total, "used": used, "free": free}
			} else {
				probeErrors["memory_bytes"] = err.Error()
			}
			if out, err := s.runOnHost(ctx, in.Host, "host_status", "df -PB1"); err == nil {
				detail["disks"] = parsers.DiskUsage(out)
			} else {
				probeErrors["disks"] = err.Error()
			}

			if len(probeErrors) > 0 {
				detail["_errors"] = probeErrors
			}

			return textResult(jsonResult(detail)), nil, nil
		},
	)
}

func (s *Server) registerHosts() {
	type Input struct{}
	mcp.AddTool(s.mcpServer,
		&mcp.Tool{
			Name:        "hosts",
			Description: "List configured hosts with their addresses and the commands each is allowed to run.",
		},
		func(ctx context.Context, req *mcp.CallToolRequest, in Input) (*mcp.CallToolResult, any, error) {
			type entry struct {
				Name            string   `json:"name"`
				Address         string   `json:"address"`
				User            string   `json:"user"`
				AllowedCommands []string `json:"allowed_commands"`
			}
			out := make([]entry, 0, len(s.config.Hosts))
			for name, h := range s.config.Hosts {
				out = append(out, entry{
					Name:            name,
					Address:         h.Address,
					User:            h.User,
					AllowedCommands: h.AllowedCommands,
				})
			}
			return textResult(jsonResult(map[string]any{"hosts": out})), nil, nil
		},
	)
}
