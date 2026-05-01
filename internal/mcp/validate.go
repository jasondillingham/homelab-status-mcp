package mcp

import (
	"fmt"
	"regexp"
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
