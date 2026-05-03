package mcp

import (
	"fmt"
	"regexp"
	"strings"
)

// User-supplied args (unit names, container names) must match these patterns.
// Any character outside the pattern means the arg gets rejected before the
// command is built.
var (
	reUnitName  = regexp.MustCompile(`^[a-zA-Z0-9._@\-]+$`)
	reContainer = regexp.MustCompile(`^[a-zA-Z0-9._\-]+$`)
)

func validateUnit(unit string) error {
	if unit == "" {
		return fmt.Errorf("unit is required")
	}
	if len(unit) > 128 {
		return fmt.Errorf("unit name too long")
	}
	if !reUnitName.MatchString(unit) {
		return fmt.Errorf("unit %q has invalid characters (allowed: alphanumerics, dot, underscore, dash, @)", unit)
	}
	return nil
}

func validateContainer(container string) error {
	if container == "" {
		return fmt.Errorf("container is required")
	}
	if len(container) > 128 {
		return fmt.Errorf("container name too long")
	}
	if !reContainer.MatchString(container) {
		return fmt.Errorf("container %q has invalid characters", container)
	}
	return nil
}

func validateLines(lines int, max int) error {
	if lines < 0 {
		return fmt.Errorf("lines must be >= 0")
	}
	if max > 0 && lines > max {
		return fmt.Errorf("lines must be <= %d", max)
	}
	return nil
}

// validateDevicePath checks a /dev/X path is well-formed. Used by disk_health.
// Hoisted out of the tool handler so the validation rules live next to the
// other validators, keeping the security-relevant code in one place.
func validateDevicePath(device string) error {
	if device == "" {
		return fmt.Errorf("device is required — pass e.g. /dev/nvme0n1 or /dev/sda. Run lsblk -d on the host to list available devices")
	}
	if !strings.HasPrefix(device, "/dev/") {
		return fmt.Errorf("device must start with /dev/")
	}
	for _, ch := range device {
		if !(ch == '/' || ch == '_' || ch == '-' ||
			(ch >= 'a' && ch <= 'z') ||
			(ch >= 'A' && ch <= 'Z') ||
			(ch >= '0' && ch <= '9')) {
			return fmt.Errorf("device contains invalid character %q", ch)
		}
	}
	return nil
}
