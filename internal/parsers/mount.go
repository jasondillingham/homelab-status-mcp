package parsers

import "strings"

// MountPoint is one row from `mount` output.
type MountPoint struct {
	Source     string   `json:"source"`      // device path or host:/share for NFS
	Target     string   `json:"target"`      // mountpoint
	FSType     string   `json:"fstype"`
	Options    []string `json:"options"`
	IsReadOnly bool     `json:"read_only"`
	IsRemote   bool     `json:"remote,omitempty"` // nfs / cifs / sshfs / fuse.*
}

// MountPoints parses `mount` output. Format per line:
//
//	<source> on <target> type <fstype> (<options>)
//
// e.g.
//
//	/dev/nvme0n1p2 on / type ext4 (rw,relatime,errors=remount-ro)
//	10.0.0.10:/volume1/share on /mnt/nas type nfs (rw,sync,vers=4.1)
//
// We extract the four canonical fields plus a parsed options list and a
// few derived booleans (read_only, remote) that callers commonly care
// about ("is my NFS mount writable? is anything mounted over CIFS?").
func MountPoints(out string) []MountPoint {
	var mounts []MountPoint
	for _, raw := range strings.Split(out, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		// Parse using token markers: "on", "type", "(...)" — these are
		// stable across decades of util-linux mount.
		onIdx := strings.Index(line, " on ")
		typeIdx := strings.Index(line, " type ")
		parenStart := strings.Index(line, "(")
		parenEnd := strings.LastIndex(line, ")")
		// Note `<= parenStart` not `< parenStart`: if start == end the
		// parens are empty (e.g. "...(...)") and the slice expression
		// `line[parenStart+1:parenEnd]` would have start > end and
		// panic. Skip those rows; we couldn't extract options anyway.
		if onIdx < 0 || typeIdx < 0 || parenStart < 0 || parenEnd <= parenStart {
			continue
		}
		source := strings.TrimSpace(line[:onIdx])
		target := strings.TrimSpace(line[onIdx+len(" on ") : typeIdx])
		fstype := strings.TrimSpace(line[typeIdx+len(" type ") : parenStart])
		opts := splitMountOptions(line[parenStart+1 : parenEnd])

		mp := MountPoint{
			Source:  source,
			Target:  target,
			FSType:  fstype,
			Options: opts,
		}
		for _, o := range opts {
			if o == "ro" {
				mp.IsReadOnly = true
				break
			}
		}
		mp.IsRemote = isRemoteFS(fstype)
		mounts = append(mounts, mp)
	}
	return mounts
}

func splitMountOptions(s string) []string {
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func isRemoteFS(fstype string) bool {
	switch fstype {
	case "nfs", "nfs4", "cifs", "smb3", "sshfs", "fuse.sshfs", "9p":
		return true
	}
	return strings.HasPrefix(fstype, "fuse.")
}
