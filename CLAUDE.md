# CLAUDE.md

Guidance for Claude Code when working in this repository.

## What this is

`homelab-status-mcp` is a Go MCP server that exposes read-only observability tools over a fleet of SSH-reachable hosts. It is designed to give an LLM enough access to *answer questions* about infrastructure state without enough access to *break* anything.

## Build & Run

```bash
make build          # compiles to bin/homelab-status-mcp
make run            # build + run as MCP stdio server
make tidy           # go mod tidy
make clean          # rm -rf bin/
```

Speaks JSON-RPC on stdin/stdout. No HTTP listener.

## Architecture

- **cmd/homelab-status-mcp/main.go** — entry point. Loads config, opens audit log, creates server.
- **internal/config/** — YAML loader for `~/.config/homelab-status-mcp/hosts.yaml`. Each host has `address`, `user`, `ssh_key`, and a strict `allowed_commands` list.
- **internal/audit/** — append-only JSON-line audit logger. Every tool call writes one entry.
- **internal/ssh/** — SSH client wrapper. **The only file in the codebase that opens an SSH connection.** Enforces the allowlist + injection guards before any session is created. Caches connections per address.
- **internal/parsers/** — output parsers for `uptime`, `free`, `df`, `ss`, `ps`, `docker ps --format json`. Adding a new probe usually means adding a parser here.
- **internal/mcp/** — server scaffolding + tool registrations split by category:
  - `validate.go` — regex validators for user-supplied args (unit names, container names, line counts, device paths)
  - `helpers.go` — `runOnHost` wrapper that pairs an SSH call with audit logging
  - `tools_summary.go` — `summary`, `host_status`, `hosts`
  - `tools_docker.go` — `docker_ps`, `docker_logs`
  - `tools_service.go` — `systemctl_status`, `journalctl_tail`
  - `tools_system.go` — `ports`, `processes`, `disk_health`

## Stdout discipline

Stdout is reserved for MCP JSON-RPC. **Never** write logs or debug prints to stdout. All logging goes to stderr or the audit log.

## Security model

There are three layers of defense, all enforced server-side:

1. **Tools never assemble commands with raw user input.** Args are validated against tight regex first. `validate.go` defines the patterns.
2. **`ssh.checkInjection`** rejects shell metacharacters (`;`, `|`, `` ` ``, `$(`, `${`, `&&`, `||`, `>`, `<`, `&`).
3. **`ssh.checkAllowlist`** requires the command to match an `allowed_commands` prefix from the host's config (followed by end-of-string or space).

A bug in any one layer is meant to be caught by another. If you're adding a new tool, **do not bypass any of these.** Build the command from a string template + validated args, run it through `runOnHost`, never call `ssh.Run` directly with concatenated user input.

## Adding a new tool

1. Decide the command. Add the prefix to the example `hosts.yaml` allowlist + document it in the README.
2. Define an `Input` struct with `jsonschema` tags. Required fields go in the type; optional get `,omitempty`.
3. Validate user-supplied args using helpers in `validate.go` (or add new ones).
4. Build the command with a `fmt.Sprintf` from the template + validated args.
5. Call `s.runOnHost(ctx, host, "tool_name", cmd)`.
6. Parse output with a parser in `internal/parsers/` if needed.
7. Return `textResult(jsonResult(...))`.

Pattern reference: `tools_docker.go::registerDockerLogs` is the cleanest example of a tool that takes user-supplied args.

## Pre-public checklist

The repo is currently **private** at `github.com/jasondillingham/homelab-status-mcp`. Before flipping it public:

### Required

- [ ] **Verify no internal IPs, hostnames, usernames, or paths leak.** The example `hosts.yaml` uses `192.168.1.50` and `youruser` — keep it that way. Grep the repo for any private IP ranges, internal hostnames, real usernames, and place names tied to your network, and audit the hits.
- [ ] **Test on a fresh clone against a throwaway host.** `git clone` to /tmp, `make build`, point at a real (but expendable) box, exercise each tool. Make sure the README walkthrough works without tribal knowledge.
- [ ] **Re-read README's security section.** It's the load-bearing pitch for this project. Make sure the framing is honest about what's protected and what isn't.
- [ ] **Confirm the LICENSE is correct** (MIT, copyright 2026 Jason Dillingham).
- [ ] **Verify `HostKeyCallback` policy.** Currently `gossh.InsecureIgnoreHostKey()` for ergonomics — fine for a personal homelab, **not** fine if the README's "what's *not* in v0.1" section doesn't mention it. Either add `known_hosts` support OR explicitly call out the trust model in the README.

### Strongly recommended

- [ ] **Add tests.** At minimum: parser table-driven tests (sample `df -PB1`, `ss -tlnp`, `docker ps --format json` outputs → expected structs). And a `TestCheckInjection` that proves every dangerous metacharacter is rejected.
- [ ] **Add a `.github/workflows/build.yml`** GitHub Action — `go build ./...` + `go test ./...`.
- [ ] **Audit log rotation.** Currently the log grows unbounded. Either rotate at 100 MB or document that the user should rotate it externally.
- [ ] **Sample audit log entries in README.** Show what an audit log line looks like — concrete is better than abstract for selling the security story.
- [ ] **Add a "non-goals" section to README.** Explicitly: "no mutation tools, ever. If you want to restart a service, do it yourself." Heads off feature requests that would erode the safety story.
- [ ] **Write a blog post.** This is the strongest portfolio piece you have for "I think carefully about LLM access to infrastructure." Title candidates: "Letting Claude into my homelab — but only this far", "An MCP server's security model in three layers", "Read-only observability for AI agents".

### Nice to have

- [ ] **Add `wg_peers host=X`** as a concrete example of the v0.1 SSH-tool pattern. Already in the README's allowlist examples, but no actual tool.
- [ ] **Streaming variants** of `docker_logs` and `journalctl_tail` over MCP SSE. v0.2.
- [ ] **API integrations** (Synology, Cloudflare, Uptime Kuma, Home Assistant). v0.2 — mentioned in the README but not implemented.
- [ ] **Per-host tool subset.** Currently every tool is exposed for every host; a host with no Docker shouldn't show `docker_ps`. Could be filtered at server boot based on what's in each host's allowlist.

### Flip-it-public command

```bash
gh repo edit jasondillingham/homelab-status-mcp --visibility public --accept-visibility-change-consequences
git tag v0.1.0
git push --tags
gh release create v0.1.0 --generate-notes
```

## Future work (not blocking public release)

- Synology DSM API integration → `nas_health`
- Cloudflare API → `cloudflare_tunnels`
- Uptime Kuma API → `uptime_monitors`
- Home Assistant API → `ha_status`
- Streaming long-running probes via MCP SSE
- known_hosts-based SSH host key verification
- Per-host tool subset filtering
