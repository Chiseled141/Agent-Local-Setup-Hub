package platform

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func putCLI(t *testing.T, dir, command string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		command += ".exe"
	}
	path := filepath.Join(dir, command)
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, nil, 0755); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestAgentCatalog(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	want := strings.Fields("agy aider amp auggie claude cline cn codebuddy codex copilot crush cursor-agent droid dsh gemini goose hermes junie kilo kimi kiro-cli openclaw opencode openhands oz pi qodercli qwen vibe")
	slices.Sort(want)
	for _, cmd := range want {
		putCLI(t, dir, cmd)
	}
	for _, cmd := range []string{"agent", "qoder", "kiro", "cursor", "ollama", "kilocode", "deepseek-harness"} {
		putCLI(t, dir, cmd)
	}
	a := NewWithBase(t.TempDir(), t.TempDir())
	rep, err := a.ScanEnvironment()
	if err != nil {
		t.Fatal(err)
	}
	if got := rep.Categories["agents"]; !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	ids := map[string]bool{}
	for _, cli := range rep.AgentCLIs {
		if cli.ID == "" || ids[cli.ID] || cli.Name == "" || filepath.Dir(cli.Path) != dir || normalizeBinName(cli.Path) != cli.Command {
			t.Fatalf("bad CLI record: %+v", cli)
		}
		ids[cli.ID] = true
		_, _, _, _, kind, _, ok := matchProcessSpec(cli.Command, []string{cli.Command})
		if !ok || kind != "cli" {
			t.Errorf("missing process rule for %s", cli.Command)
		}
	}
	if len(ids) != len(want) {
		t.Fatalf("got %d CLI records", len(ids))
	}
}

func TestAgentFallbacks(t *testing.T) {
	home, dir := t.TempDir(), t.TempDir()
	t.Setenv("PATH", dir)
	a := NewWithBase(home, t.TempDir())
	for _, cmd := range []string{"amp", "opencode"} {
		path := putCLI(t, filepath.Join(home, "."+cmd, "bin"), cmd)
		if got := LookupAgentCLI(a, cmd); got.Path != path {
			t.Errorf("fallback: %+v", got)
		}
		primary := putCLI(t, dir, cmd)
		if got := LookupAgentCLI(a, cmd); got.Path != primary {
			t.Errorf("PATH precedence: %+v", got)
		}
	}
	for _, cmd := range []string{"agent", "cursor", "kiro", "qoder", "ollama"} {
		putCLI(t, dir, cmd)
	}
	for _, id := range []string{"cursor", "kiro", "qoder", "ollama"} {
		if got := LookupAgentCLI(a, id); got.Path != "" {
			t.Errorf("false match: %+v", got)
		}
	}
	if runtime.GOOS != "windows" {
		dir = t.TempDir()
		t.Setenv("PATH", dir)
		target := putCLI(t, home, "cursor-agent")
		if err := os.Symlink(target, filepath.Join(dir, "agent")); err != nil {
			t.Fatal(err)
		}
		if got := LookupAgentCLI(a, "cursor"); got.Command != "agent" || got.Path == "" {
			t.Errorf("missing Cursor alias: %+v", got)
		}
	}
}

func TestHarnessRunners(t *testing.T) {
	for raw, want := range map[string]string{
		"npx @github/copilot@latest":                                         "githubcopilot",
		"node /lib/node_modules/@continuedev/cli/dist/index.js":              "continue",
		"node /lib/node_modules/@earendil-works/pi-coding-agent/dist/cli.js": "pi",
		"uvx mistral-vibe":                    "mistral-vibe",
		"npx @augmentcode/auggie":             "auggie",
		"npx @github/copilot-language-server": "",
		"python3 pi.py":                       "",
		"node scripts/cn.js":                  "",
		"agent":                               "",
		"cursor":                              "",
		"qoder":                               "",
		"rg copilot":                          "",
	} {
		id, _, _, _, _, _, _ := matchProcessSpec(raw, strings.Fields(raw))
		if id != want {
			t.Errorf("%s: got %q, want %q", raw, id, want)
		}
	}
}
