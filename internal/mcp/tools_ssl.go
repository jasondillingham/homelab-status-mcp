package mcp

import (
	"context"
	"sync"

	"github.com/jasondillingham/homelab-status-mcp/internal/sslcheck"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func (s *Server) registerSSLCerts() {
	type Input struct {
		Hosts []string `json:"hosts" jsonschema:"List of TLS endpoints to check. Each entry can be just a hostname (defaults to port 443) or host:port (e.g. 'mqtt.example.com:8883'). Required, max 20 entries."`
	}
	mcp.AddTool(s.mcpServer,
		&mcp.Tool{
			Name: "ssl_certs",
			Description: "Check TLS certificate expiry and details for a list of hosts. Returns each host's leaf-cert expiry (days remaining), full chain summary (subject, issuer, SAN list, signature algorithm), and flags for expired / not-yet-valid / self-signed certs. Uses InsecureSkipVerify so it succeeds even on broken certs (those are exactly the findings you want). Hosts probed in parallel; per-host failures don't block the rest.",
		},
		func(ctx context.Context, req *mcp.CallToolRequest, in Input) (*mcp.CallToolResult, any, error) {
			if len(in.Hosts) == 0 {
				return errResult("hosts is required (at least one entry)"), nil, nil
			}
			if len(in.Hosts) > 20 {
				return errResult("hosts is capped at 20 entries to keep total runtime bounded; split into multiple calls if you need more"), nil, nil
			}

			results := make([]sslcheck.HostResult, len(in.Hosts))
			var wg sync.WaitGroup
			for i, raw := range in.Hosts {
				host, port, err := sslcheck.SplitHostPort(raw)
				if err != nil {
					results[i] = sslcheck.HostResult{Host: raw, Error: err.Error()}
					continue
				}
				wg.Add(1)
				go func(idx int, h string, p int) {
					defer wg.Done()
					results[idx] = sslcheck.Check(ctx, h, p)
				}(i, host, port)
			}
			wg.Wait()

			expiringSoon := 0
			expired := 0
			for _, r := range results {
				if !r.OK {
					continue
				}
				if r.LeafExpiryDays < 0 {
					expired++
				} else if r.LeafExpiryDays < 30 {
					expiringSoon++
				}
			}

			return textResult(jsonResult(map[string]any{
				"checked":           len(results),
				"expiring_within_30d": expiringSoon,
				"expired":           expired,
				"results":           results,
			})), nil, nil
		},
	)
}
