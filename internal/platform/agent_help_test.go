package platform

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestGuideRoutes(t *testing.T) {
	for _, tc := range []struct {
		id, topic string
		want      []string
	}{
		{"pi", "", []string{"--help"}},
		{"opencode", "mcp", []string{"mcp", "--help"}},
		{"githubcopilot", "permissions", []string{"help", "permissions"}},
		{"kiro", "all", []string{"--help-all"}},
		{"oz", "", []string{"help"}},
		{"oz", "agent run", []string{"help", "agent", "run"}},
		{"kilocode", "models", []string{"help", "models"}},
		{"qoder", "mcp list", []string{"mcp", "list", "--help"}},
		{"antigravity", "conversations", []string{"help", "conversations"}},
		{"codex", "exec", []string{"help", "exec"}},
		{"claude", "agents", []string{"agents", "--help"}},
	} {
		args, err := guideArgs(tc.id, tc.topic)
		if err != nil || !slices.Equal(args, tc.want) {
			t.Errorf("%+v: %v %v", tc, args, err)
		}
	}
	for _, bad := range []string{"--version", "mcp;ls", "exec hello", "mcp add --url x", "login", "../bin", "mcp\nlist"} {
		if _, err := guideArgs("codex", bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestGuideLimit(t *testing.T) {
	var buf guideBuffer
	data := bytes.Repeat([]byte("a"), guideLimit+100)
	for range 2 {
		if n, err := buf.Write(data); n != len(data) || err != nil {
			t.Fatal(n, err)
		}
	}
	if buf.buf.Len() != guideLimit || !buf.truncated {
		t.Fatal("unbounded guide")
	}
}

func TestGuideIsolation(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a Unix shell fixture")
	}
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	t.Setenv("AMB_GUIDE_TEST_SECRET", "must not leak")
	script := `#!/bin/sh
[ -z "$AMB_GUIDE_TEST_SECRET" ] && [ "$HOME" = "$TMPDIR" ] || exit 1
printf '%s\n%s\n' "$*" "$HOME" >&2
`
	if err := os.WriteFile(filepath.Join(dir, "agy"), []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	a := NewWithBase(dir, dir)
	guide, err := ReadAgentGuide(context.Background(), a, "antigravity", "mcp")
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(guide.Help, "\n")
	if len(lines) != 2 || lines[0] != "help mcp" || lines[1] == "" {
		t.Fatalf("%+v", guide)
	}
	if _, err := os.Stat(lines[1]); !os.IsNotExist(err) {
		t.Fatal("guide home was not cleaned up")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := ReadAgentGuide(ctx, a, "antigravity", ""); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestCatalogHelpTopics(t *testing.T) {
	a := NewWithBase(t.TempDir(), t.TempDir())
	seen := map[string]bool{}
	for _, cli := range ScanAgentCLIs(a) {
		seen[cli.ID] = true
		for _, topic := range append([]string{""}, cli.HelpTopics...) {
			args, err := guideArgs(cli.ID, topic)
			if err != nil || len(args) == 0 || !(args[0] == "help" || args[0] == "--help-all" || args[len(args)-1] == "--help") {
				t.Errorf("%s %q is not a help command: %v %v", cli.ID, topic, args, err)
			}
		}
		if _, err := guideArgs(cli.ID, "mcp --version"); err == nil {
			t.Errorf("%s accepted arbitrary input", cli.ID)
		}
	}
	for id := range guideTopics {
		if !seen[id] {
			t.Errorf("unknown agent %q", id)
		}
	}
}
