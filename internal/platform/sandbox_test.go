package platform

import (
	"context"
	"testing"
)

func TestParseSandboxMode(t *testing.T) {
	cases := []struct {
		in      string
		want    SandboxMode
		wantErr bool
	}{
		{"", SandboxUnconfined, false},
		{"unconfined", SandboxUnconfined, false},
		{"UNCONFINED", SandboxUnconfined, false},
		{"read-only", SandboxReadOnly, false},
		{"readonly", SandboxReadOnly, false},
		{"workspace-write", SandboxWorkspaceWrite, false},
		{"invalid-mode", "", true},
	}
	for _, tc := range cases {
		got, err := ParseSandboxMode(tc.in)
		if tc.wantErr {
			if err == nil {
				t.Fatalf("ParseSandboxMode(%q) expected error, got %q", tc.in, got)
			}
			continue
		}
		if err != nil || got != tc.want {
			t.Fatalf("ParseSandboxMode(%q) = (%q, %v), want (%q, nil)", tc.in, got, err, tc.want)
		}
	}
}

func TestConfineCommandUnconfinedAndValidation(t *testing.T) {
	tmp := t.TempDir()
	cmd, err := ConfineCommand(context.Background(), SandboxPolicy{
		Mode:    SandboxUnconfined,
		WorkDir: tmp,
	}, "go", "version")
	if err != nil {
		t.Fatalf("ConfineCommand(unconfined) failed: %v", err)
	}
	if cmd.Dir != tmp {
		t.Fatalf("cmd.Dir = %q, want %q", cmd.Dir, tmp)
	}

	if _, err := ConfineCommand(context.Background(), SandboxPolicy{Mode: SandboxUnconfined}, ""); err == nil {
		t.Fatalf("expected error for empty binary path")
	}
	if _, err := ConfineCommand(context.Background(), SandboxPolicy{Mode: "bogus"}, "go"); err == nil {
		t.Fatalf("expected error for invalid sandbox mode")
	}

	caps := ProbeSandbox()
	if caps.OS == "" || caps.Backend == "" || caps.Detail == "" {
		t.Fatalf("expected populated SandboxCapabilities, got %+v", caps)
	}
}
