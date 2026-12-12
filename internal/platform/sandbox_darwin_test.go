//go:build darwin

package platform

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

func TestBuildSeatbeltProfileDarwin(t *testing.T) {
	roProf, err := buildSeatbeltProfile(SandboxPolicy{
		Mode:         SandboxReadOnly,
		AllowNetwork: false,
	})
	if err != nil {
		t.Fatalf("buildSeatbeltProfile(read-only) failed: %v", err)
	}
	if !strings.Contains(roProf, "(deny file-write*)") {
		t.Fatalf("expected deny file-write* in read-only profile: %s", roProf)
	}
	if !strings.Contains(roProf, "(deny network-outbound (remote ip))") {
		t.Fatalf("expected network deny when AllowNetwork=false: %s", roProf)
	}
	if strings.Contains(roProf, "(subpath ") {
		t.Fatalf("read-only profile should not allow subpath writes: %s", roProf)
	}

	tmp := t.TempDir()
	extra := filepath.Join(tmp, "out")
	wwProf, err := buildSeatbeltProfile(SandboxPolicy{
		Mode:         SandboxWorkspaceWrite,
		WorkDir:      tmp,
		WritePaths:   []string{extra},
		AllowNetwork: true,
	})
	if err != nil {
		t.Fatalf("buildSeatbeltProfile(workspace-write) failed: %v", err)
	}
	if strings.Contains(wwProf, "(deny network-outbound") {
		t.Fatalf("did not expect network deny when AllowNetwork=true: %s", wwProf)
	}
	resolvedExtra, _ := resolvePathBestEffort(extra)
	if !strings.Contains(wwProf, "(allow file-write* (subpath "+sbplQuote(resolvedExtra)+"))") {
		t.Fatalf("expected subpath allow for %q in profile: %s", resolvedExtra, wwProf)
	}

	if _, err := buildSeatbeltProfile(SandboxPolicy{
		Mode:    SandboxWorkspaceWrite,
		WorkDir: "/tmp/bad\nline",
	}); err == nil {
		t.Fatalf("expected error for newline in sandbox path")
	}

	if got := sbplQuote(`a"b\c`); got != `"a\"b\\c"` {
		t.Fatalf("unexpected sbplQuote: %s", got)
	}
}

func TestConfineCommandDarwinAndFailClosed(t *testing.T) {
	origLookup := sandboxExecLookup
	t.Cleanup(func() { sandboxExecLookup = origLookup })

	sandboxExecLookup = func(name string) (string, error) {
		return "/usr/bin/sandbox-exec", nil
	}
	cmd, err := ConfineCommand(context.Background(), SandboxPolicy{
		Mode:    SandboxReadOnly,
		WorkDir: t.TempDir(),
	}, "/bin/echo", "hi")
	if err != nil {
		t.Fatalf("ConfineCommand(read-only) failed: %v", err)
	}
	if cmd.Path != "/usr/bin/sandbox-exec" {
		t.Fatalf("cmd.Path = %q, want /usr/bin/sandbox-exec", cmd.Path)
	}
	if len(cmd.Args) < 5 || cmd.Args[1] != "-p" || cmd.Args[3] != "--" || cmd.Args[4] != "/bin/echo" {
		t.Fatalf("unexpected sandbox-exec argv: %v", cmd.Args)
	}

	// Missing sandbox-exec must fail closed with ErrSandboxUnavailable.
	sandboxExecLookup = func(string) (string, error) {
		return "", errors.New("missing")
	}
	_, err = ConfineCommand(context.Background(), SandboxPolicy{Mode: SandboxReadOnly}, "/bin/echo", "hi")
	if !errors.Is(err, ErrSandboxUnavailable) {
		t.Fatalf("expected ErrSandboxUnavailable, got %v", err)
	}
}
