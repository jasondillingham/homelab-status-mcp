package parsers

import "strings"

// FailedUnit is one entry from `systemctl list-units --state=failed`.
// The columns are UNIT, LOAD, ACTIVE, SUB, DESCRIPTION.
type FailedUnit struct {
	Unit        string `json:"unit"`
	Load        string `json:"load,omitempty"`
	Active      string `json:"active,omitempty"`
	Sub         string `json:"sub,omitempty"`
	Description string `json:"description,omitempty"`
}

// FailedUnits parses `systemctl list-units --state=failed --no-pager` output.
// Format:
//
//	UNIT                LOAD   ACTIVE SUB    DESCRIPTION
//	● my.service        loaded failed failed Description here
//	● other.timer       loaded failed failed Another description
//
//	2 loaded units listed.
//
// We skip header / footer / empty lines and emit one struct per "● <unit>"
// row. The leading bullet is decoration; the second token is the actual
// unit name.
func FailedUnits(out string) []FailedUnit {
	var units []FailedUnit
	for _, raw := range strings.Split(out, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		// Skip header (no leading bullet) and footer ("N loaded units listed.").
		if !strings.HasPrefix(line, "●") {
			continue
		}
		// Drop the bullet, then split on whitespace. Description has spaces;
		// re-join after the first 4 fields.
		rest := strings.TrimSpace(strings.TrimPrefix(line, "●"))
		fields := strings.Fields(rest)
		if len(fields) < 4 {
			continue
		}
		u := FailedUnit{
			Unit:   fields[0],
			Load:   fields[1],
			Active: fields[2],
			Sub:    fields[3],
		}
		if len(fields) > 4 {
			u.Description = strings.Join(fields[4:], " ")
		}
		units = append(units, u)
	}
	return units
}
