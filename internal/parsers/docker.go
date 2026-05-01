package parsers

import (
	"encoding/json"
	"strings"
)

// Container is the shape of one row from `docker ps --format '{{json .}}'`.
type Container struct {
	ID        string `json:"id"`
	Names     string `json:"names"`
	Image     string `json:"image"`
	Status    string `json:"status"`
	State     string `json:"state"`
	Ports     string `json:"ports"`
	CreatedAt string `json:"created_at,omitempty"`
}

// DockerPS parses the JSON-line output of `docker ps --format '{{json .}}'`.
// Each line is one JSON object (NOT a JSON array).
func DockerPS(out string) []Container {
	var containers []Container
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		// Docker uses uppercase keys (ID, Names, Image, Status, State, Ports, CreatedAt)
		var raw map[string]any
		if err := json.Unmarshal([]byte(line), &raw); err != nil {
			continue
		}
		c := Container{
			ID:        str(raw, "ID"),
			Names:     str(raw, "Names"),
			Image:     str(raw, "Image"),
			Status:    str(raw, "Status"),
			State:     str(raw, "State"),
			Ports:     str(raw, "Ports"),
			CreatedAt: str(raw, "CreatedAt"),
		}
		containers = append(containers, c)
	}
	return containers
}

func str(m map[string]any, k string) string {
	if v, ok := m[k]; ok {
		if s, ok := v.(string); ok {
			return s
		}
	}
	return ""
}
