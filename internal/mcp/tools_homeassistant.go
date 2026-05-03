package mcp

import (
	"context"

	"github.com/jasondillingham/homelab-status-mcp/internal/homeassistant"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func (s *Server) registerHomeAssistantStates() {
	type Input struct {
		Domain string `json:"domain,omitempty" jsonschema:"Filter by entity domain (e.g. 'sensor', 'binary_sensor', 'light', 'switch', 'climate'). Omit to return all entities."`
	}
	mcp.AddTool(s.mcpServer,
		&mcp.Tool{
			Name: "home_assistant_states",
			Description: "List current entity states from a Home Assistant instance. Returns each entity's id, " +
				"state, domain, friendly name, unit of measurement, last_changed/last_updated. Optional domain " +
				"filter so you can ask 'what are all my temperature sensors reading?' without sifting through " +
				"binary_sensors and switches. Reads HOME_ASSISTANT_URL / HOME_ASSISTANT_TOKEN env vars.",
		},
		func(ctx context.Context, req *mcp.CallToolRequest, in Input) (*mcp.CallToolResult, any, error) {
			baseURL, token, err := homeassistant.EnvCredentials()
			if err != nil {
				return errResult(err.Error()), nil, nil
			}
			client, err := homeassistant.NewClient(baseURL, token)
			if err != nil {
				return errResult(err.Error()), nil, nil
			}
			states, err := client.ListStates(ctx, in.Domain)
			if err != nil {
				return errResult(err.Error()), nil, nil
			}
			return textResult(jsonResult(map[string]any{
				"base_url":     baseURL,
				"domain":       in.Domain,
				"entity_count": len(states),
				"entities":     states,
			})), nil, nil
		},
	)
}

func (s *Server) registerHomeAssistantHistory() {
	type Input struct {
		EntityID string `json:"entity_id" jsonschema:"Full entity id (e.g. 'sensor.living_room_temperature') (required)"`
		Hours    int    `json:"hours,omitempty" jsonschema:"How many hours of history to fetch. Default 24."`
	}
	mcp.AddTool(s.mcpServer,
		&mcp.Tool{
			Name: "home_assistant_history",
			Description: "Fetch state-change history for one Home Assistant entity over the past N hours " +
				"(default 24). Useful for answering 'when did the front door last open?' or 'how often did " +
				"the AC cycle today?' Returns a list of state snapshots with their last_changed timestamps.",
		},
		func(ctx context.Context, req *mcp.CallToolRequest, in Input) (*mcp.CallToolResult, any, error) {
			if in.EntityID == "" {
				return errResult("entity_id is required"), nil, nil
			}
			baseURL, token, err := homeassistant.EnvCredentials()
			if err != nil {
				return errResult(err.Error()), nil, nil
			}
			client, err := homeassistant.NewClient(baseURL, token)
			if err != nil {
				return errResult(err.Error()), nil, nil
			}
			points, err := client.EntityHistory(ctx, in.EntityID, in.Hours)
			if err != nil {
				return errResult(err.Error()), nil, nil
			}
			return textResult(jsonResult(map[string]any{
				"base_url":   baseURL,
				"entity_id":  in.EntityID,
				"hours":      in.Hours,
				"point_count": len(points),
				"history":    points,
			})), nil, nil
		},
	)
}
