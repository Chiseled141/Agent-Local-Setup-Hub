package hub

import (
	"testing"

	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/permissions"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/registry"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/skills"
)

func TestDefaultCatalogValid(t *testing.T) {
	cat := DefaultCatalog()
	if len(cat.MCPServers) == 0 {
		t.Fatalf("expected curated MCP servers in default catalog")
	}
	if len(cat.Skills) == 0 {
		t.Fatalf("expected curated skills in default catalog")
	}

	seenMCP := make(map[string]bool, len(cat.MCPServers))
	for _, s := range cat.MCPServers {
		if s.ID == "" {
			t.Fatalf("MCP template missing ID: %+v", s)
		}
		if seenMCP[s.ID] {
			t.Fatalf("duplicate MCP template ID %q", s.ID)
		}
		seenMCP[s.ID] = true
		if s.Title == "" || s.Category == "" || s.Description == "" {
			t.Fatalf("MCP template %q missing metadata fields", s.ID)
		}
		switch s.Transport {
		case "stdio":
			if s.Command == "" {
				t.Fatalf("stdio MCP template %q missing command", s.ID)
			}
		case "http":
			if s.URL == "" {
				t.Fatalf("http MCP template %q missing URL", s.ID)
			}
		default:
			t.Fatalf("MCP template %q has invalid transport %q", s.ID, s.Transport)
		}
	}

	seenSkills := make(map[string]bool, len(cat.Skills))
	foundAmb := false
	for _, sk := range cat.Skills {
		if err := skills.ValidateSlug(sk.Slug); err != nil {
			t.Fatalf("invalid curated skill slug %q: %v", sk.Slug, err)
		}
		if seenSkills[sk.Slug] {
			t.Fatalf("duplicate skill template slug %q", sk.Slug)
		}
		seenSkills[sk.Slug] = true
		if sk.Name == "" || sk.Category == "" || sk.Description == "" || sk.Content == "" {
			t.Fatalf("skill template %q missing required fields", sk.Slug)
		}
		if sk.Slug == "amb" {
			foundAmb = true
			if sk.Content != skills.DefaultAmbSkillMD {
				t.Fatalf("curated amb skill content does not match skills.DefaultAmbSkillMD")
			}
		}
	}
	if !foundAmb {
		t.Fatalf("expected built-in amb skill in curated catalog")
	}
}

func TestHubPresets(t *testing.T) {
	catalog := DefaultCatalog()
	servers, skills := map[string]bool{}, map[string]bool{}
	for _, s := range catalog.MCPServers {
		servers[s.ID] = true
	}
	for _, s := range catalog.Skills {
		skills[s.Slug] = true
	}
	cfg := registry.Default()
	cfg.Permissions = registry.PermissionsConfig{Mode: "permissive", Deny: []string{"mcp:git:git_log"}}
	seen := map[string]bool{}
	for _, p := range catalog.Presets {
		if seen[p.Name] || p.Name == "" {
			t.Fatalf("invalid preset %q", p.Name)
		}
		seen[p.Name] = true
		for _, id := range p.Servers {
			if !servers[id] {
				t.Errorf("unknown server %s", id)
			}
		}
		for _, id := range p.Skills {
			if !skills[id] {
				t.Errorf("unknown skill %s", id)
			}
		}
		cfg.ActiveHub = &registry.HubPolicy{ReadOnlyGit: p.ReadOnlyGit, RequireApproval: p.Approval}
		ev := permissions.New(cfg.EffectivePermissions())
		if ev.Check("mcp:git:git_log", false, true) != permissions.Deny {
			t.Fatal("global deny lost")
		}
		switch p.Name {
		case "Code Review":
			if ev.Check("mcp:git:git_status", false, false) != permissions.Allow {
				t.Error("status blocked")
			}
			for _, tool := range []string{"git_commit", "git_checkout", "unknown"} {
				if ev.Check("mcp:git:"+tool, false, true) != permissions.Deny {
					t.Errorf("allowed %s", tool)
				}
			}
		case "Database":
			for _, id := range p.Servers {
				if ev.Check("mcp:"+id+":query", false, false) != permissions.RequireApproval {
					t.Errorf("missing approval for %s", id)
				}
			}
		}
	}
	for _, name := range []string{"Web Development", "Code Review", "Database", "Research"} {
		if !seen[name] {
			t.Errorf("missing %s", name)
		}
	}
}
