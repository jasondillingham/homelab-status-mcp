package mcp

import (
	"testing"
)

// TestConditionalCatalogConsistency makes sure conditionalToolCatalog and
// the conditional registers map in registerTools stay in sync. A tool
// added to one but not the other would silently fail to register.
func TestConditionalCatalogConsistency(t *testing.T) {
	catalog := conditionalToolCatalog()
	if len(catalog) == 0 {
		t.Fatal("conditionalToolCatalog returned empty list — that's wrong")
	}

	// Every catalog entry must have non-empty Name and Prefix.
	seen := map[string]bool{}
	for _, tool := range catalog {
		if tool.Name == "" {
			t.Errorf("catalog entry missing Name: %+v", tool)
		}
		if tool.Prefix == "" {
			t.Errorf("catalog entry %q missing Prefix", tool.Name)
		}
		if seen[tool.Name] {
			t.Errorf("duplicate tool name in catalog: %q", tool.Name)
		}
		seen[tool.Name] = true
	}

	// Every catalog name must be a known tool name. We don't have a runtime
	// way to enumerate every registerXxx method, but we can at least check
	// the names look like valid tool names (lowercase, underscores).
	for _, tool := range catalog {
		for _, ch := range tool.Name {
			ok := (ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9') || ch == '_'
			if !ok {
				t.Errorf("tool name %q contains non-snake-case character %q", tool.Name, ch)
				break
			}
		}
	}
}

// TestAlwaysOnToolsHasNoDuplicates ensures the always-on list is clean.
// host_capabilities reads from this list, so duplicates would show up
// twice in its output.
func TestAlwaysOnToolsHasNoDuplicates(t *testing.T) {
	seen := map[string]bool{}
	for _, name := range alwaysOnTools {
		if seen[name] {
			t.Errorf("duplicate always-on tool: %q", name)
		}
		seen[name] = true
	}
}

// TestAlwaysOnAndConditionalDisjoint ensures no tool appears in BOTH the
// always-on list and the conditional catalog. A tool that's in both would
// be double-registered (panic from the SDK) or skip the per-host pre-flight
// check it should have.
func TestAlwaysOnAndConditionalDisjoint(t *testing.T) {
	conditional := map[string]bool{}
	for _, t := range conditionalToolCatalog() {
		conditional[t.Name] = true
	}
	for _, name := range alwaysOnTools {
		if conditional[name] {
			t.Errorf("tool %q is in BOTH alwaysOnTools and conditionalToolCatalog — pick one", name)
		}
	}
}

// TestConditionalRegistersCatalogParity ensures every entry in
// conditionalToolCatalog has a matching register function in
// conditionalRegisters. A drifted catalog would log.Fatalf at boot — this
// test catches it at `go test` time instead. Constructed with a zero-value
// Server so we don't need real config to walk the map keys.
func TestConditionalRegistersCatalogParity(t *testing.T) {
	s := &Server{}
	registers := s.conditionalRegisters()

	for _, tool := range conditionalToolCatalog() {
		fn, ok := registers[tool.Name]
		if !ok {
			t.Errorf("catalog tool %q is missing from conditionalRegisters()", tool.Name)
			continue
		}
		if fn == nil {
			t.Errorf("catalog tool %q has a nil register function", tool.Name)
		}
	}

	// And the reverse — a register without a catalog entry would never fire.
	catalogNames := map[string]bool{}
	for _, tool := range conditionalToolCatalog() {
		catalogNames[tool.Name] = true
	}
	for name := range registers {
		if !catalogNames[name] {
			t.Errorf("conditionalRegisters has entry %q with no catalog entry — it'll never be registered", name)
		}
	}
}

// TestCoreAlwaysOnToolsPresent — sanity check that the four core tools
// (summary, host_status, hosts, host_capabilities) are in alwaysOnTools.
// Removing any of these would be a real regression — those are the
// answers-you-always-need tools.
func TestCoreAlwaysOnToolsPresent(t *testing.T) {
	required := []string{"summary", "host_status", "hosts", "host_capabilities"}
	for _, want := range required {
		found := false
		for _, name := range alwaysOnTools {
			if name == want {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("alwaysOnTools missing required tool %q", want)
		}
	}
}
