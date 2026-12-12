package doctor

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/installer"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/platform"
)

func TestDoctorIncludesOpenCodeAndHermes(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	tmp := t.TempDir()
	home := filepath.Join(tmp, "home")
	cfgDir := filepath.Join(tmp, "cfg")
	p := platform.NewWithBase(home, cfgDir)

	checkMap := func(rep *Report) map[string]Check {
		out := make(map[string]Check, len(rep.Checks))
		for _, c := range rep.Checks {
			out[c.Name] = c
		}
		return out
	}

	// 1. Not installed -> ok ("not installed on this machine").
	rep1 := checkMap(Run(p))
	for _, key := range []string{"agent:opencode", "agent:hermes"} {
		c, ok := rep1[key]
		if !ok || c.Status != "ok" {
			t.Fatalf("expected %s ok when absent, got %+v (ok=%v)", key, c, ok)
		}
	}

	// 2. Config/dir present without amb -> warn.
	ocCfg, _ := p.OpenCodeConfigPath()
	_ = os.MkdirAll(filepath.Dir(ocCfg), 0o755)
	_ = os.WriteFile(ocCfg, []byte(`{"mcp":{"lambda":{"command":"lambda"}},"notes":"amb"}`), 0o600)

	hCfg, _ := p.HermesConfigPath()
	_ = os.MkdirAll(filepath.Dir(hCfg), 0o755)

	rep2 := checkMap(Run(p))
	for _, key := range []string{"agent:opencode", "agent:hermes"} {
		c, ok := rep2[key]
		if !ok || c.Status != "warn" {
			t.Fatalf("expected %s warn before install, got %+v (ok=%v)", key, c, ok)
		}
	}

	// 3. After Install -> ok.
	if _, err := installer.Install(p, installer.Options{
		AmbBinary: "/usr/local/bin/amb",
		Agents:    []string{"opencode", "hermes"},
	}); err != nil {
		t.Fatalf("Install failed: %v", err)
	}
	rep3 := checkMap(Run(p))
	for _, key := range []string{"agent:opencode", "agent:hermes"} {
		c, ok := rep3[key]
		if !ok || c.Status != "ok" {
			t.Fatalf("expected %s ok after install, got %+v (ok=%v)", key, c, ok)
		}
	}
}
