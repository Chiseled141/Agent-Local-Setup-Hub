package platform

import (
	"testing"
)

func TestParseUnixPSOutput(t *testing.T) {
	sample := `
  101     1 /opt/homebrew/bin/claude --model sonnet
  102   101 node /usr/local/lib/node_modules/@openai/codex/bin/codex.js --full-auto
  103     1 /Applications/LM Studio.app/Contents/MacOS/LM Studio
  104   103 /Applications/LM Studio.app/Contents/Frameworks/LM Studio Helper.app/Contents/MacOS/LM Studio Helper --type=renderer
  bad   1   ignored
`
	procs := parseUnixPSOutput(sample)
	if len(procs) != 4 {
		t.Fatalf("expected 4 parsed processes, got %d (%+v)", len(procs), procs)
	}
	if procs[0].PID != 101 || procs[0].PPID != 1 || procs[0].Command != "/opt/homebrew/bin/claude --model sonnet" {
		t.Fatalf("unexpected first process: %+v", procs[0])
	}
	if procs[2].PID != 103 || procs[2].Command != "/Applications/LM Studio.app/Contents/MacOS/LM Studio" {
		t.Fatalf("unexpected macOS app process: %+v", procs[2])
	}
}

func TestParseLsofCwdOutput(t *testing.T) {
	sample := "p101\nfcwd\nn/Users/dev/project-a\np202\nfcwd\nn/Users/dev/project b\np303\n"
	cwds := parseLsofCwdOutput(sample)
	if cwds[101] != "/Users/dev/project-a" {
		t.Fatalf("expected /Users/dev/project-a, got %q", cwds[101])
	}
	if cwds[202] != "/Users/dev/project b" {
		t.Fatalf("expected /Users/dev/project b, got %q", cwds[202])
	}
	if _, exists := cwds[303]; exists {
		t.Fatalf("did not expect CWD entry for pid 303")
	}
}

func TestMatchRunningAgents(t *testing.T) {
	procs := []rawProcess{
		// Self process must be excluded.
		{PID: 999, PPID: 1, Command: "/usr/local/bin/claude --version", CWD: "/Users/dev/repo"},
		// Direct CLI.
		{PID: 100, PPID: 50, Command: "/opt/homebrew/bin/claude --model sonnet", CWD: "/Users/dev/my-app"},
		// Runtime-wrapped CLI + parent-child dedup (npx -> node).
		{PID: 200, PPID: 50, Command: "npx @openai/codex --full-auto", CWD: "/Users/dev/api"},
		{PID: 201, PPID: 200, Command: "node /opt/node_modules/@openai/codex/bin/codex.js --full-auto", CWD: "/Users/dev/api"},
		// Connected `amb serve` child process -> should mark parent/grandparent claude PID 100 as via_amb.
		{PID: 105, PPID: 100, Command: "/usr/local/bin/amb serve", CWD: "/Users/dev/my-app"},
		// Non-serve amb commands must NOT trigger via_amb and must not appear as running agents.
		{PID: 106, PPID: 50, Command: "/usr/local/bin/amb ui"},
		// Python module CLI.
		{PID: 300, PPID: 50, Command: "python3 -m hermes_cli chat", CWD: "/Users/dev"},
		// Desktop app main binary + renderer helper (helper must be ignored).
		{PID: 400, PPID: 1, Command: "/Applications/Cursor.app/Contents/MacOS/Cursor"},
		{PID: 401, PPID: 400, Command: "/Applications/Cursor.app/Contents/Frameworks/Cursor Helper.app/Contents/MacOS/Cursor Helper --type=renderer"},
		{PID: 402, PPID: 1, Command: "/Applications/LM Studio.app/Contents/MacOS/LM Studio"},
		// Ollama serve qualifies; plain `ollama list` does not.
		{PID: 500, PPID: 1, Command: "/usr/local/bin/ollama serve"},
		{PID: 501, PPID: 1, Command: "/usr/local/bin/ollama list"},
		// False-positive commands mentioning agent names in args must NOT match.
		{PID: 600, PPID: 50, Command: "rg claude /Users/dev/my-app"},
		{PID: 601, PPID: 50, Command: "vim codex.go"},
		{PID: 602, PPID: 50, Command: `git commit -m "gemini"`},
		// Secret flag and token sanitization.
		{PID: 700, PPID: 50, Command: "gemini --api-key sk-secret123456 --token=ghp_abc123 prompt", CWD: "/"},
	}

	got := matchRunningAgents(procs, 999, "/Users/dev")

	if len(got) != 7 {
		t.Fatalf("expected 7 matched agents, got %d: %+v", len(got), got)
	}

	// Verify sort order: CLIs (with via_amb first, then Name) before apps (by Name).
	wantOrder := []struct {
		id     string
		kind   string
		viaAMB bool
		pid    int
		folder string
	}{
		{id: "claude", kind: "cli", viaAMB: true, pid: 100, folder: "my-app"},
		{id: "codex", kind: "cli", viaAMB: false, pid: 201, folder: "api"},
		{id: "gemini", kind: "cli", viaAMB: false, pid: 700, folder: "/"},
		{id: "hermes", kind: "cli", viaAMB: false, pid: 300, folder: "~"},
		{id: "ollama", kind: "cli", viaAMB: false, pid: 500, folder: ""},
		{id: "cursor", kind: "app", viaAMB: false, pid: 400, folder: ""},
		{id: "lmstudio", kind: "app", viaAMB: false, pid: 402, folder: ""},
	}

	for i, w := range wantOrder {
		g := got[i]
		if g.ID != w.id || g.Kind != w.kind || g.ViaAMB != w.viaAMB || g.PID != w.pid || g.Folder != w.folder {
			t.Fatalf("index %d mismatch: got %+v, want %+v", i, g, w)
		}
	}

	if got[0].Command != "claude --model sonnet" {
		t.Fatalf("expected sanitized claude command, got %q", got[0].Command)
	}
	if got[1].Command != "codex --full-auto" {
		t.Fatalf("expected deduped codex command, got %q", got[1].Command)
	}
	if got[2].Command != "gemini --api-key *** --token=*** prompt" {
		t.Fatalf("expected redacted gemini command, got %q", got[2].Command)
	}
}

func TestAgentCLIProcesses(t *testing.T) {
	for cmd, want := range map[string]string{
		"/home/user/.local/bin/agy":      "antigravity",
		"/home/user/.local/bin/qodercli": "qoder",
		"/home/user/.local/bin/codex":    "codex",
	} {
		id, _, _, _, kind, _, ok := matchProcessSpec(cmd, []string{cmd})
		if !ok || id != want || kind != "cli" {
			t.Errorf("%s matched %q (%s), want %s CLI", cmd, id, kind, want)
		}
	}
}
