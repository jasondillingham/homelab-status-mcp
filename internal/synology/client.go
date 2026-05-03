// Package synology is a thin client for Synology DSM's Web API. Auth uses
// username/password against /webapi/auth.cgi to acquire a session ID, which
// is then passed as `_sid` on subsequent calls. We deliberately keep the
// client small — just enough surface to power the read-only homelab-mcp
// tools (volume health, system info). DSM has dozens more endpoints; we
// add them as MCP tools demand.
//
// Credentials are read from environment variables to keep them out of MCP
// tool inputs (which would otherwise log to the conversation):
//
//	SYNOLOGY_BASE_URL  e.g. http://10.0.0.10:5000 or https://nas:5001
//	SYNOLOGY_USERNAME
//	SYNOLOGY_PASSWORD
//
// Per-call BaseURL overrides are allowed; per-call passwords are not, since
// they'd land in the conversation transcript.
package synology

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// maxResponseBytes caps every response body we read. DSM responses are
// small JSON; a 50 MB body would mean either a misconfigured target or a
// compromised host trying to OOM the MCP. Surface as an explicit error so
// the caller sees what happened.
const maxResponseBytes = 50 << 20

// readCapped is io.ReadAll with a hard byte limit. Reads one byte past the
// cap so we can detect overflow versus an exact-fit response.
func readCapped(r io.Reader) ([]byte, error) {
	buf, err := io.ReadAll(io.LimitReader(r, maxResponseBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(buf)) > maxResponseBytes {
		return nil, fmt.Errorf("response exceeded %d-byte cap", maxResponseBytes)
	}
	return buf, nil
}

// errBodyMax caps how much of the upstream response body we splice into
// error messages. Without this, a 50 MB response that we couldn't parse
// would render as a 50 MB error string in the audit log + MCP transcript.
const errBodyMax = 512

// truncForError returns body as a string, truncating to errBodyMax with a
// "...[truncated]" sentinel. Used in error wrapping where we want the head
// of the body for diagnostics without dumping megabytes.
func truncForError(b []byte) string {
	if len(b) <= errBodyMax {
		return string(b)
	}
	return string(b[:errBodyMax]) + "...[truncated]"
}

// EnvCredentials reads SYNOLOGY_BASE_URL/USERNAME/PASSWORD from the
// environment. Returns an error if any of the three is missing — callers
// should pass that error straight through to the user so they know exactly
// which env var to set.
func EnvCredentials() (baseURL, username, password string, err error) {
	baseURL = os.Getenv("SYNOLOGY_BASE_URL")
	username = os.Getenv("SYNOLOGY_USERNAME")
	password = os.Getenv("SYNOLOGY_PASSWORD")
	missing := []string{}
	if baseURL == "" {
		missing = append(missing, "SYNOLOGY_BASE_URL")
	}
	if username == "" {
		missing = append(missing, "SYNOLOGY_USERNAME")
	}
	if password == "" {
		missing = append(missing, "SYNOLOGY_PASSWORD")
	}
	if len(missing) > 0 {
		return "", "", "", fmt.Errorf("synology integration requires %s in environment — set them where the MCP server runs",
			strings.Join(missing, ", "))
	}
	return baseURL, username, password, nil
}

type Client struct {
	baseURL  string
	username string
	password string
	http     *http.Client
}

// NewClient returns a Client. baseURL must be the DSM root (e.g.
// http://nas:5000). The username/password pair is held in memory for the
// life of the client to support refresh-on-401, but never logged.
func NewClient(baseURL, username, password string) (*Client, error) {
	u, err := url.Parse(baseURL)
	if err != nil {
		return nil, fmt.Errorf("invalid base URL: %w", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, fmt.Errorf("base URL must be http or https (got %q)", u.Scheme)
	}
	if u.Host == "" {
		return nil, fmt.Errorf("base URL is missing a host")
	}
	return &Client{
		baseURL:  strings.TrimRight(baseURL, "/"),
		username: username,
		password: password,
		http:     newHTTPClient(),
	}, nil
}

// newHTTPClient builds the Client used for every DSM call. Refuses to
// follow redirects: Synology's web API doesn't issue them in normal
// operation, and a compromised or misconfigured DSM could redirect to
// internal-network services (SSRF) or strip our POST body and resubmit.
// Authorization is in a session cookie, not a header — Go's default
// stripping doesn't help here, so we just don't redirect at all.
func newHTTPClient() *http.Client {
	return &http.Client{
		Timeout: 15 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// login authenticates against /webapi/auth.cgi and returns the session ID
// (sid). Sessions on DSM expire after some time; callers that hit a
// session-invalidated error should call login again. We don't auto-refresh
// because all our reads are one-shot.
//
// Credentials go in a POST body (not URL query) so a transport error from
// http.Client.Do — which Go reports as *url.Error containing the request
// URL — can't leak the password into error logs / audit / MCP transcript.
func (c *Client) login(ctx context.Context) (string, error) {
	form := url.Values{}
	form.Set("api", "SYNO.API.Auth")
	form.Set("version", "3")
	form.Set("method", "login")
	form.Set("account", c.username)
	form.Set("passwd", c.password)
	form.Set("session", "homelab-mcp")
	form.Set("format", "sid")

	target := c.baseURL + "/webapi/auth.cgi"
	req, err := http.NewRequestWithContext(ctx, "POST", target, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := c.http.Do(req)
	if err != nil {
		return "", fmt.Errorf("synology login: %w", err)
	}
	defer resp.Body.Close()
	body, err := readCapped(resp.Body)
	if err != nil {
		return "", err
	}

	var parsed struct {
		Data struct {
			SID string `json:"sid"`
		} `json:"data"`
		Success bool `json:"success"`
		Error   struct {
			Code int `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return "", fmt.Errorf("parse login response: %w (body: %s)", err, truncForError(body))
	}
	if !parsed.Success {
		return "", fmt.Errorf("synology login failed (DSM error code %d) — verify SYNOLOGY_USERNAME/PASSWORD; the user may need 'Web API' permission",
			parsed.Error.Code)
	}
	if parsed.Data.SID == "" {
		return "", fmt.Errorf("synology login returned empty sid (body: %s)", truncForError(body))
	}
	return parsed.Data.SID, nil
}

// logout invalidates the session. Best-effort — we ignore errors since the
// session expires on its own and a stale session is harmless.
//
// SID goes in a POST body, not a URL query, for the same reason login does:
// keep session credentials out of *url.Error strings, DSM access logs, and
// any reverse-proxy access log between us and DSM.
func (c *Client) logout(ctx context.Context, sid string) {
	form := url.Values{}
	form.Set("api", "SYNO.API.Auth")
	form.Set("version", "1")
	form.Set("method", "logout")
	form.Set("session", "homelab-mcp")
	form.Set("_sid", sid)

	target := c.baseURL + "/webapi/auth.cgi"
	req, err := http.NewRequestWithContext(ctx, "POST", target, strings.NewReader(form.Encode()))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, _ := c.http.Do(req)
	if resp != nil {
		resp.Body.Close()
	}
}

// Volume is the shape of one volume entry from SYNO.Storage.CGI.Storage.
type Volume struct {
	ID          string  `json:"id"`
	Status      string  `json:"status"`
	FSType      string  `json:"fs_type,omitempty"`
	SizeTotalGB float64 `json:"size_total_gb"`
	SizeUsedGB  float64 `json:"size_used_gb"`
	SizeFreeGB  float64 `json:"size_free_gb"`
	UsedPercent float64 `json:"used_percent"`
	RAIDType    string  `json:"raid_type,omitempty"`
	NumDisks    int     `json:"num_disks,omitempty"`
}

// LoadVolumes fetches volume info for the configured DSM. Logs in, calls
// SYNO.Storage.CGI.Storage.load_info, parses the volume list, logs out.
func (c *Client) LoadVolumes(ctx context.Context) ([]Volume, error) {
	sid, err := c.login(ctx)
	if err != nil {
		return nil, err
	}
	defer c.logout(ctx, sid)

	form := url.Values{}
	form.Set("api", "SYNO.Storage.CGI.Storage")
	form.Set("version", "1")
	form.Set("method", "load_info")
	form.Set("_sid", sid)

	target := c.baseURL + "/webapi/entry.cgi"
	req, err := http.NewRequestWithContext(ctx, "POST", target, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("synology storage call: %w", err)
	}
	defer resp.Body.Close()
	body, err := readCapped(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("synology storage returned HTTP %d: %s", resp.StatusCode, truncForError(body))
	}

	var parsed struct {
		Data struct {
			Volumes []rawVolume `json:"volumes"`
		} `json:"data"`
		Success bool `json:"success"`
		Error   struct {
			Code int `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("parse storage response: %w (body: %s)", err, truncForError(body))
	}
	if !parsed.Success {
		return nil, fmt.Errorf("synology storage call failed (DSM error code %d)", parsed.Error.Code)
	}

	out := make([]Volume, 0, len(parsed.Data.Volumes))
	for _, v := range parsed.Data.Volumes {
		// DSM serializes volume sizes as decimal strings of bytes (a quirk
		// to dodge JS precision issues). Surface a parse error rather than
		// silently reporting 0 GB if the string is unexpected.
		var totalBytes, usedBytes int64
		if v.Size.Total != "" {
			if _, err := fmt.Sscanf(v.Size.Total, "%d", &totalBytes); err != nil {
				return nil, fmt.Errorf("volume %q: parse size.total %q: %w", v.ID, v.Size.Total, err)
			}
		}
		if v.Size.Used != "" {
			if _, err := fmt.Sscanf(v.Size.Used, "%d", &usedBytes); err != nil {
				return nil, fmt.Errorf("volume %q: parse size.used %q: %w", v.ID, v.Size.Used, err)
			}
		}
		totalGB := float64(totalBytes) / (1024 * 1024 * 1024)
		usedGB := float64(usedBytes) / (1024 * 1024 * 1024)
		freeGB := totalGB - usedGB
		var pct float64
		if totalBytes > 0 {
			pct = float64(usedBytes) / float64(totalBytes) * 100
		}
		out = append(out, Volume{
			ID:          v.ID,
			Status:      v.Status,
			FSType:      v.FSType,
			SizeTotalGB: totalGB,
			SizeUsedGB:  usedGB,
			SizeFreeGB:  freeGB,
			UsedPercent: pct,
			RAIDType:    v.RAIDType,
			NumDisks:    v.NumDisks,
		})
	}
	return out, nil
}

// SystemUtilization is the snapshot from SYNO.Core.System.Utilization.
// All values are point-in-time samples — call again to track trends.
type SystemUtilization struct {
	CPUUserPercent   float64 `json:"cpu_user_percent"`
	CPUSystemPercent float64 `json:"cpu_system_percent"`
	CPUIOWaitPercent float64 `json:"cpu_iowait_percent"`
	CPUOtherPercent  float64 `json:"cpu_other_percent"`
	CPUTotalPercent  float64 `json:"cpu_total_percent"`

	MemoryTotalGB float64 `json:"memory_total_gb"`
	MemoryUsedGB  float64 `json:"memory_used_gb"`
	MemoryFreeGB  float64 `json:"memory_free_gb"`
	MemoryCachedGB float64 `json:"memory_cached_gb"`
	MemoryUsedPercent float64 `json:"memory_used_percent"`

	// Network rates in bytes per second across the active interface.
	NetRxBytesPerSec int64 `json:"net_rx_bytes_per_sec"`
	NetTxBytesPerSec int64 `json:"net_tx_bytes_per_sec"`

	// Disk I/O rates in bytes per second.
	DiskReadBytesPerSec  int64 `json:"disk_read_bytes_per_sec"`
	DiskWriteBytesPerSec int64 `json:"disk_write_bytes_per_sec"`
}

// LoadSystemUtilization fetches the current CPU/memory/network/disk usage
// snapshot from DSM's SYNO.Core.System.Utilization API. One call returns
// the current sample; call again later to see trends.
func (c *Client) LoadSystemUtilization(ctx context.Context) (*SystemUtilization, error) {
	sid, err := c.login(ctx)
	if err != nil {
		return nil, err
	}
	defer c.logout(ctx, sid)

	form := url.Values{}
	form.Set("api", "SYNO.Core.System.Utilization")
	form.Set("version", "1")
	form.Set("method", "get")
	form.Set("_sid", sid)

	target := c.baseURL + "/webapi/entry.cgi"
	req, err := http.NewRequestWithContext(ctx, "POST", target, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("synology utilization call: %w", err)
	}
	defer resp.Body.Close()
	body, err := readCapped(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("synology utilization returned HTTP %d: %s", resp.StatusCode, truncForError(body))
	}

	var parsed struct {
		Data    rawUtilization `json:"data"`
		Success bool           `json:"success"`
		Error   struct {
			Code int `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("parse utilization response: %w (body: %s)", err, truncForError(body))
	}
	if !parsed.Success {
		return nil, fmt.Errorf("synology utilization call failed (DSM error code %d)", parsed.Error.Code)
	}

	d := parsed.Data

	// DSM's memory shape varies by version. The reliable fields are
	// memory_size (total in MB on DSM 7) or mem_total (KB on older). Be
	// defensive and prefer whichever has a non-zero value.
	const kib = 1024.0
	const mib = 1024 * kib
	const gib = 1024 * mib
	memTotalBytes := float64(d.Memory.MemTotal) * kib
	if d.Memory.MemorySize > 0 {
		memTotalBytes = float64(d.Memory.MemorySize) * mib
	}
	memUsedPct := d.Memory.RealUsage // 0-100

	cpuTotal := d.CPU.UserLoad + d.CPU.SystemLoad + d.CPU.IOWaitLoad + d.CPU.OtherLoad

	return &SystemUtilization{
		CPUUserPercent:    float64(d.CPU.UserLoad),
		CPUSystemPercent:  float64(d.CPU.SystemLoad),
		CPUIOWaitPercent:  float64(d.CPU.IOWaitLoad),
		CPUOtherPercent:   float64(d.CPU.OtherLoad),
		CPUTotalPercent:   float64(cpuTotal),
		MemoryTotalGB:     memTotalBytes / gib,
		MemoryUsedPercent: float64(memUsedPct),
		MemoryUsedGB:      memTotalBytes * float64(memUsedPct) / 100 / gib,
		MemoryFreeGB:      memTotalBytes * float64(100-memUsedPct) / 100 / gib,
		MemoryCachedGB:    float64(d.Memory.Cached) * kib / gib,
		NetRxBytesPerSec:  pickNetRate(d.Network, "rx"),
		NetTxBytesPerSec:  pickNetRate(d.Network, "tx"),
		DiskReadBytesPerSec:  d.Disk.Total.ReadByte,
		DiskWriteBytesPerSec: d.Disk.Total.WriteByte,
	}, nil
}

// pickNetRate returns the rx or tx rate. DSM reports a per-interface array
// plus an aggregate "total" entry; we prefer the aggregate when present and
// fall back to summing the per-interface entries. Single-pass: walk once,
// remember the total if we see it, and accumulate the sum in parallel.
func pickNetRate(nets []rawNetEntry, dir string) int64 {
	var total int64
	var totalSeen bool
	var sum int64
	for _, n := range nets {
		var v int64
		if dir == "rx" {
			v = n.Rx
		} else {
			v = n.Tx
		}
		if n.Device == "total" {
			total = v
			totalSeen = true
			continue
		}
		sum += v
	}
	if totalSeen {
		return total
	}
	return sum
}

type rawUtilization struct {
	CPU struct {
		UserLoad     int `json:"user_load"`
		SystemLoad   int `json:"system_load"`
		IOWaitLoad   int `json:"iowait_load"`
		OtherLoad    int `json:"other_load"`
	} `json:"cpu"`
	Memory struct {
		MemTotal   int64 `json:"mem_total"`     // KB on older DSM
		MemorySize int64 `json:"memory_size"`   // MB on DSM 7
		RealUsage  int   `json:"real_usage"`    // 0-100 percent
		Cached     int64 `json:"cached"`        // KB
	} `json:"memory"`
	Network []rawNetEntry `json:"network"`
	Disk    struct {
		Total rawDiskEntry `json:"total"`
	} `json:"disk"`
}

type rawNetEntry struct {
	Device string `json:"device"`
	Rx     int64  `json:"rx"`
	Tx     int64  `json:"tx"`
}

type rawDiskEntry struct {
	ReadByte  int64 `json:"read_byte"`
	WriteByte int64 `json:"write_byte"`
}

// rawVolume mirrors DSM's wire format. Sizes are returned as strings of
// bytes (DSM API quirk — int64 in JSON would be more obvious but the API
// historically used strings to dodge JS precision issues).
type rawVolume struct {
	ID       string `json:"id"`
	Status   string `json:"status"`
	FSType   string `json:"fs_type"`
	RAIDType string `json:"raid_type"`
	NumDisks int    `json:"num_disks"`
	Size     struct {
		Total string `json:"total"`
		Used  string `json:"used"`
	} `json:"size"`
}
