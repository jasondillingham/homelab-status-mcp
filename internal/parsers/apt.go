package parsers

import "strings"

// AptUpdate is one upgradable package from `apt list --upgradable`.
type AptUpdate struct {
	Package        string `json:"package"`
	NewVersion     string `json:"new_version,omitempty"`
	CurrentVersion string `json:"current_version,omitempty"`
	Repository     string `json:"repository,omitempty"`
	Architecture   string `json:"architecture,omitempty"`
	IsSecurity     bool   `json:"is_security,omitempty"`
}

// AptUpdates parses `apt list --upgradable` output. Format per line:
//
//	pkg/repo new-version arch [upgradable from: current-version]
//
// e.g.
//
//	curl/jammy-security 7.81.0-1ubuntu1.20 amd64 [upgradable from: 7.81.0-1ubuntu1.18]
//
// IsSecurity is derived heuristically: the repo string contains "-security"
// (Ubuntu) or "Debian-Security" (Debian). Not perfect but covers the common
// distros without needing a separate `unattended-upgrades --dry-run` parse.
func AptUpdates(out string) []AptUpdate {
	var updates []AptUpdate
	for _, raw := range strings.Split(out, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		// Skip the header lines: "Listing..." / "Done"
		if strings.HasPrefix(line, "Listing") || strings.HasPrefix(line, "WARNING") {
			continue
		}
		// Format: pkg/repo version arch [upgradable from: oldversion]
		fields := strings.Fields(line)
		if len(fields) < 3 {
			continue
		}
		pkgRepo := fields[0]
		newVer := fields[1]
		arch := fields[2]

		var pkg, repo string
		if i := strings.Index(pkgRepo, "/"); i > 0 {
			pkg = pkgRepo[:i]
			repo = pkgRepo[i+1:]
		} else {
			pkg = pkgRepo
		}

		var currentVer string
		if i := strings.Index(line, "[upgradable from:"); i >= 0 {
			tail := line[i+len("[upgradable from:"):]
			if j := strings.Index(tail, "]"); j > 0 {
				currentVer = strings.TrimSpace(tail[:j])
			}
		}

		updates = append(updates, AptUpdate{
			Package:        pkg,
			NewVersion:     newVer,
			CurrentVersion: currentVer,
			Repository:     repo,
			Architecture:   arch,
			IsSecurity:     isSecurityRepo(repo),
		})
	}
	return updates
}

func isSecurityRepo(repo string) bool {
	if repo == "" {
		return false
	}
	r := strings.ToLower(repo)
	return strings.Contains(r, "-security") || strings.Contains(r, "security-updates")
}
