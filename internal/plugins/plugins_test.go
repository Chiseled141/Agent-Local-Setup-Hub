package plugins

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/platform"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/registry"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/skills"
)

func TestPluginsCatalogAndDetection(t *testing.T) {
	tmp := t.TempDir()
	home := filepath.Join(tmp, "home")
	cfgDir := filepath.Join(tmp, "cfg")

	// Simulate local Blender and FreeCAD installations via app support/config dirs.
	blenderDir := filepath.Join(home, "Library", "Application Support", "Blender")
	freecadDir := filepath.Join(home, ".config", "FreeCAD")
	for _, dir := range []string{blenderDir, freecadDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", dir, err)
		}
	}

	p := platform.NewWithBase(home, cfgDir)
	cfg := &registry.Config{
		Version: 1,
		Servers: []registry.ServerConfig{
			{Name: "blender", Enabled: true, Transport: "stdio", Command: "uvx", Args: []string{"blender-mcp"}},
			{Name: "unity", Enabled: false, Transport: "stdio", Command: "uvx", Args: []string{"--from", "mcpforunityserver", "mcp-for-unity"}},
		},
	}

	list := DetectAll(p, cfg)
	if len(list) != 20 {
		t.Fatalf("expected 20 plugins, got %d", len(list))
	}

	seen := make(map[string]PluginStatus, len(list))
	for _, pl := range list {
		if pl.ID == "" || pl.Name == "" || pl.Category == "" || pl.Description == "" || pl.BridgeType == "" || pl.HostSetup == "" || pl.Icon == "" {
			t.Fatalf("plugin %q has missing metadata: %+v", pl.ID, pl)
		}
		if _, dup := seen[pl.ID]; dup {
			t.Fatalf("duplicate plugin ID %q", pl.ID)
		}
		seen[pl.ID] = pl

		if pl.MCP.ServerName == "" {
			t.Fatalf("plugin %q missing MCP server_name", pl.ID)
		}
		switch pl.MCP.Transport {
		case "stdio":
			if pl.MCP.Command == "" {
				t.Fatalf("stdio plugin %q missing command", pl.ID)
			}
		case "http":
			if pl.MCP.URL == "" {
				t.Fatalf("http plugin %q missing URL", pl.ID)
			}
		default:
			t.Fatalf("plugin %q has invalid transport %q", pl.ID, pl.MCP.Transport)
		}

		if pl.Skill != nil {
			if err := skills.ValidateSlug(pl.Skill.Slug); err != nil {
				t.Fatalf("plugin %q companion skill has invalid slug %q: %v", pl.ID, pl.Skill.Slug, err)
			}
			if pl.Skill.Name == "" || pl.Skill.Description == "" || pl.Skill.Content == "" {
				t.Fatalf("plugin %q companion skill missing required fields", pl.ID)
			}
		}
	}

	blender := seen["blender"]
	if !blender.Detected || blender.Location == "" {
		t.Fatalf("expected blender detected with location, got %+v", blender)
	}
	if !blender.Configured || !blender.Enabled || blender.Status != "active" {
		t.Fatalf("expected blender status active, got %+v", blender)
	}

	freecad := seen["freecad"]
	if !freecad.Detected || freecad.Location == "" {
		t.Fatalf("expected freecad detected with location, got %+v", freecad)
	}
	if freecad.Configured || freecad.Status != "detected" {
		t.Fatalf("expected freecad status detected, got %+v", freecad)
	}

	unity := seen["unity"]
	if !unity.Configured || unity.Enabled || unity.Status != "disabled" {
		t.Fatalf("expected unity status disabled, got %+v", unity)
	}

	// Verify sort order: active (blender) before disabled (unity) before detected (freecad).
	var posBlender, posUnity, posFreeCAD = -1, -1, -1
	for i, pl := range list {
		switch pl.ID {
		case "blender":
			posBlender = i
		case "unity":
			posUnity = i
		case "freecad":
			posFreeCAD = i
		}
	}
	if !(posBlender < posUnity && posUnity < posFreeCAD) {
		t.Fatalf("unexpected status sort order: blender=%d unity=%d freecad=%d", posBlender, posUnity, posFreeCAD)
	}
}
