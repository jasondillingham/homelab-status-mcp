// Package ssh wraps golang.org/x/crypto/ssh with strong allowlist + injection
// guards. It is the only place in this codebase that opens an SSH connection.
package ssh

import (
	"bytes"
	"context"
	"fmt"
	"log"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/jasondillingham/homelab-status-mcp/internal/config"
	gossh "golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

// Result is the structured outcome of running a command on a remote host.
type Result struct {
	Host     string        `json:"host"`
	Command  string        `json:"command"`
	Stdout   string        `json:"stdout"`
	Stderr   string        `json:"stderr"`
	ExitCode int           `json:"exit_code"`
	Duration time.Duration `json:"duration"`
}

// Client opens (and caches) SSH sessions to configured hosts.
type Client struct {
	hosts           map[string]*config.Host
	mu              sync.Mutex
	conns           map[string]*gossh.Client
	hostKeyCallback gossh.HostKeyCallback
}

// New constructs a Client. knownHostsPath is the file to use for host-key
// verification; pass "" to use ~/.ssh/known_hosts, or "insecure" to disable
// verification entirely (TOFU mode). If the resolved file doesn't exist, the
// client falls back to insecure mode with a one-line stderr warning rather
// than failing to start — homelab boxes often haven't been SSH'd to from
// the MCP host yet, and a hard failure on the first probe is bad UX.
func New(hosts map[string]*config.Host, knownHostsPath string) *Client {
	cb := resolveHostKeyCallback(knownHostsPath)
	return &Client{
		hosts:           hosts,
		conns:           make(map[string]*gossh.Client),
		hostKeyCallback: cb,
	}
}

func resolveHostKeyCallback(path string) gossh.HostKeyCallback {
	if path == "" || path == "insecure" {
		if path == "insecure" {
			log.Printf("homelab-mcp: SSH host key verification DISABLED (known_hosts_path=insecure). " +
				"OK on a contained homelab LAN; not recommended over untrusted networks.")
		}
		return gossh.InsecureIgnoreHostKey()
	}
	if _, err := os.Stat(path); err != nil {
		log.Printf("homelab-mcp: known_hosts file %q not found (%v). Falling back to insecure mode. "+
			"SSH to your hosts once from this machine to populate ~/.ssh/known_hosts, or set "+
			"known_hosts_path: insecure in your config to suppress this warning.", path, err)
		return gossh.InsecureIgnoreHostKey()
	}
	cb, err := knownhosts.New(path)
	if err != nil {
		log.Printf("homelab-mcp: parse known_hosts %q failed (%v). Falling back to insecure mode.", path, err)
		return gossh.InsecureIgnoreHostKey()
	}
	return cb
}

// DefaultCommandTimeout is the wall-clock cap on a single remote command
// when the caller's ctx has no deadline. Without this, a hung remote
// (network glitch mid-output, frozen sshd, runaway journal tail) would
// pin the tool call until the MCP client gives up — which may be never.
// 30s comfortably covers everything the read-only tools issue (`uptime`,
// `df`, `apt list --upgradable`, `journalctl -n 100 --no-pager`, etc.).
const DefaultCommandTimeout = 30 * time.Second

// Run executes command on the named host, enforcing the allowlist and
// rejecting shell injection metacharacters. Output is captured and returned.
func (c *Client) Run(ctx context.Context, hostName, command string) (*Result, error) {
	// Apply a default deadline if the caller didn't set one. Tools called
	// via the MCP SDK usually inherit a ctx with timeout, but defense in
	// depth — a misconfigured client or a future code path could pass a
	// background ctx, and a hung command shouldn't be able to pin the
	// goroutine indefinitely.
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, DefaultCommandTimeout)
		defer cancel()
	}

	host, ok := c.hosts[hostName]
	if !ok {
		return nil, fmt.Errorf("unknown host %q (configured: %v)", hostName, hostNames(c.hosts))
	}
	if err := checkInjection(command); err != nil {
		return nil, err
	}
	if err := checkAllowlist(host, command); err != nil {
		return nil, err
	}

	client, err := c.dial(host)
	if err != nil {
		return nil, fmt.Errorf("ssh dial %s: %w", hostName, err)
	}

	session, err := client.NewSession()
	if err != nil {
		return nil, fmt.Errorf("ssh session %s: %w", hostName, err)
	}
	defer session.Close()

	var outBuf, errBuf bytes.Buffer
	session.Stdout = &outBuf
	session.Stderr = &errBuf

	start := time.Now()

	// Run the SSH command in a goroutine so we can honor context cancellation.
	// Without this, an MCP client disconnect or a parent timeout wouldn't
	// reach the in-flight command — it would keep running on the remote host.
	runDone := make(chan error, 1)
	go func() { runDone <- session.Run(command) }()

	select {
	case err = <-runDone:
		// command completed (success or error)
	case <-ctx.Done():
		// caller cancelled — try to interrupt the remote command, then
		// force-close the session so we don't block forever.
		_ = session.Signal(gossh.SIGINT)
		_ = session.Close()
		err = ctx.Err()
	}

	elapsed := time.Since(start)

	r := &Result{
		Host:     hostName,
		Command:  command,
		Stdout:   outBuf.String(),
		Stderr:   errBuf.String(),
		Duration: elapsed,
	}

	if err != nil {
		// Non-zero exit is reported in ExitCode, not as an error.
		if ee, ok := err.(*gossh.ExitError); ok {
			r.ExitCode = ee.ExitStatus()
			return r, nil
		}
		return r, err
	}
	return r, nil
}

func (c *Client) dial(host *config.Host) (*gossh.Client, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	addr := fmt.Sprintf("%s:%d", host.Address, host.Port)

	// Re-use a cached connection if it's still alive (cheap probe).
	if existing, ok := c.conns[addr]; ok {
		if _, _, err := existing.SendRequest("keepalive@homelab-mcp", true, nil); err == nil {
			return existing, nil
		}
		// Connection appears dead. Drop it from the cache so future calls
		// re-dial — but DON'T Close() it: another goroutine may still hold a
		// handle to this client and be in the middle of a session. Calling
		// Close() here would yank the underlying TCP connection out from
		// under that goroutine and trigger spurious "session" errors. The
		// GC will close the connection once the last reference is dropped.
		delete(c.conns, addr)
	}

	keyData, err := os.ReadFile(host.SSHKey)
	if err != nil {
		return nil, fmt.Errorf("reading ssh key %s: %w", host.SSHKey, err)
	}
	signer, err := gossh.ParsePrivateKey(keyData)
	if err != nil {
		return nil, fmt.Errorf("parsing ssh key %s: %w", host.SSHKey, err)
	}

	cfg := &gossh.ClientConfig{
		User:            host.User,
		Auth:            []gossh.AuthMethod{gossh.PublicKeys(signer)},
		HostKeyCallback: c.hostKeyCallback,
		Timeout:         10 * time.Second,
	}

	// Retry the dial on transient network failures. Two retries with brief
	// backoff covers most flaky-connection cases without making real
	// failures (auth issues, host unreachable for real) take noticeably
	// longer. We don't retry on host-key mismatch or auth errors — those
	// are deterministic and retry won't help.
	const maxAttempts = 3
	var client *gossh.Client
	var lastErr error
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		client, lastErr = gossh.Dial("tcp", addr, cfg)
		if lastErr == nil {
			break
		}
		if !isRetryableDialError(lastErr) {
			return nil, lastErr
		}
		if attempt < maxAttempts {
			time.Sleep(time.Duration(attempt) * 200 * time.Millisecond)
		}
	}
	if lastErr != nil {
		return nil, lastErr
	}
	c.conns[addr] = client
	return client, nil
}

// isRetryableDialError returns true for errors that look like transient
// network conditions (connection refused mid-handshake, EOF, timeout). Auth
// failures and host-key mismatches are deterministic — retrying won't help
// and could mask the real cause if the operator is debugging.
func isRetryableDialError(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	// gossh wraps errors in opaque strings; we have to grep them. Avoid
	// matching anything that contains "auth" or "key" — those are real
	// problems we want to surface immediately.
	if strings.Contains(msg, "auth") || strings.Contains(msg, "host key") {
		return false
	}
	for _, marker := range []string{
		"i/o timeout",
		"connection refused",
		"connection reset",
		"EOF",
		"broken pipe",
		"no route to host",
		"network is unreachable",
	} {
		if strings.Contains(msg, marker) {
			return true
		}
	}
	return false
}

func (c *Client) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	var firstErr error
	for _, conn := range c.conns {
		if err := conn.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// checkInjection rejects shell metacharacters that could be used to chain or
// redirect commands. Tools should never assemble commands using string
// concatenation of untrusted args, but this is defense-in-depth.
//
// Newline / carriage return are included because POSIX shells treat them
// as command separators — equivalent to ';' for chaining. The regex-based
// validators in mcp/validate.go already reject \n in user input, but this
// guards against a future tool author forgetting to validate.
func checkInjection(command string) error {
	dangerous := []string{";", "|", "`", "$(", "${", "&&", "||", ">", "<", "&", "\n", "\r"}
	for _, d := range dangerous {
		if strings.Contains(command, d) {
			return fmt.Errorf("command rejected: contains shell metacharacter %q", d)
		}
	}
	return nil
}

// checkAllowlist requires the command to begin with an allowlisted prefix
// (followed by end-of-string or a space). Empty allowlist denies everything.
func checkAllowlist(host *config.Host, command string) error {
	if len(host.AllowedCommands) == 0 {
		return fmt.Errorf("host %q has no allowed_commands configured — refusing to run anything", host.Address)
	}
	for _, allowed := range host.AllowedCommands {
		if command == allowed || strings.HasPrefix(command, allowed+" ") {
			return nil
		}
	}
	return fmt.Errorf("command %q not in allowlist for %s (allowed prefixes: %v)",
		command, host.Address, host.AllowedCommands)
}

func hostNames(m map[string]*config.Host) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

// CombinedOutput is a convenience that returns stdout (preferred) or stderr if
// stdout is empty. Useful when a command writes its result to either stream.
func (r *Result) CombinedOutput() string {
	if strings.TrimSpace(r.Stdout) != "" {
		return r.Stdout
	}
	return r.Stderr
}
