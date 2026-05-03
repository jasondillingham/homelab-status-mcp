package parsers

import (
	"strconv"
	"strings"
)

// ZFSPool is one pool's status from `zpool status`.
type ZFSPool struct {
	Name    string  `json:"name"`
	State   string  `json:"state"`             // ONLINE / DEGRADED / FAULTED / OFFLINE / UNAVAIL / REMOVED
	Status  string  `json:"status,omitempty"`  // free-text status line if present
	Action  string  `json:"action,omitempty"`  // recommended action, when degraded
	Scan    string  `json:"scan,omitempty"`    // scrub/resilver line
	Errors  string  `json:"errors,omitempty"`
	Vdevs   []ZFSVdev `json:"vdevs,omitempty"`
}

// ZFSVdev is one virtual device line in a pool. Captures READ/WRITE/CKSUM
// error counts so a degraded vdev jumps out.
type ZFSVdev struct {
	Name        string `json:"name"`
	State       string `json:"state"`
	ReadErrors  int    `json:"read_errors"`
	WriteErrors int    `json:"write_errors"`
	CksumErrors int    `json:"cksum_errors"`
	Indent      int    `json:"indent,omitempty"` // depth in the vdev tree (mirror, raidz, etc.)
}

// ZFSPools parses `zpool status` (no flags) output. Multiple pools come back
// in sequence; each starts with a "pool: <name>" line. Vdev table follows
// the "config:" marker and runs until "errors:" or end of input.
//
// We're intentionally permissive — zpool's text format is stable but has a
// long history of formatting variations. Skip lines we can't parse rather
// than rejecting the whole output.
func ZFSPools(out string) []ZFSPool {
	var pools []ZFSPool
	var cur *ZFSPool
	inConfig := false

	flush := func() {
		if cur != nil {
			pools = append(pools, *cur)
			cur = nil
		}
		inConfig = false
	}

	for _, raw := range strings.Split(out, "\n") {
		stripped := strings.TrimRight(raw, " \t\r")
		trimmed := strings.TrimSpace(stripped)

		if strings.HasPrefix(trimmed, "pool:") {
			flush()
			cur = &ZFSPool{Name: strings.TrimSpace(strings.TrimPrefix(trimmed, "pool:"))}
			continue
		}
		if cur == nil {
			continue
		}

		switch {
		case strings.HasPrefix(trimmed, "state:"):
			cur.State = strings.TrimSpace(strings.TrimPrefix(trimmed, "state:"))
		case strings.HasPrefix(trimmed, "status:"):
			cur.Status = strings.TrimSpace(strings.TrimPrefix(trimmed, "status:"))
		case strings.HasPrefix(trimmed, "action:"):
			cur.Action = strings.TrimSpace(strings.TrimPrefix(trimmed, "action:"))
		case strings.HasPrefix(trimmed, "scan:"):
			cur.Scan = strings.TrimSpace(strings.TrimPrefix(trimmed, "scan:"))
		case strings.HasPrefix(trimmed, "errors:"):
			cur.Errors = strings.TrimSpace(strings.TrimPrefix(trimmed, "errors:"))
			inConfig = false
		case strings.HasPrefix(trimmed, "config:"):
			inConfig = true
		case inConfig:
			// Vdev table rows. Header line: "NAME STATE READ WRITE CKSUM"
			// Data rows: "<indent>name state read write cksum"
			if strings.HasPrefix(trimmed, "NAME") || trimmed == "" {
				continue
			}
			fields := strings.Fields(trimmed)
			if len(fields) < 5 {
				continue
			}
			read, _ := strconv.Atoi(fields[2])
			write, _ := strconv.Atoi(fields[3])
			cksum, _ := strconv.Atoi(fields[4])
			// Indent: count leading whitespace in the original (pre-trim) line.
			indent := 0
			for i := 0; i < len(stripped); i++ {
				if stripped[i] == ' ' || stripped[i] == '\t' {
					indent++
				} else {
					break
				}
			}
			cur.Vdevs = append(cur.Vdevs, ZFSVdev{
				Name:        fields[0],
				State:       fields[1],
				ReadErrors:  read,
				WriteErrors: write,
				CksumErrors: cksum,
				Indent:      indent,
			})
		}
	}
	flush()
	return pools
}
