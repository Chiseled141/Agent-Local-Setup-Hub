package platform

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// ErrSandboxUnavailable indicates a requested OS sandbox confinement mode could not
// be established on this host (fail-closed: never fall back to unconfined execution).
var ErrSandboxUnavailable = errors.New("SANDBOX_UNAVAILABLE")

// SandboxMode controls OS-level filesystem/network confinement for subprocesses.
type SandboxMode string

const (
	SandboxUnconfined     SandboxMode = "unconfined"
	SandboxReadOnly       SandboxMode = "read-only"
	SandboxWorkspaceWrite SandboxMode = "workspace-write"
)

// SandboxPolicy defines call-scoped confinement rules for command wrappers and stdio MCP servers.
type SandboxPolicy struct {
	Mode         SandboxMode
	WorkDir      string
	WritePaths   []string
	AllowNetwork bool
}

// SandboxCapabilities describes the host OS sandbox backend availability.
type SandboxCapabilities struct {
	OS        string `json:"os"`
	Backend   string `json:"backend"`
	Available bool   `json:"available"`
	Detail    string `json:"detail"`
}

// ParseSandboxMode validates and normalizes a configured sandbox mode string.
func ParseSandboxMode(raw string) (SandboxMode, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "unconfined":
		return SandboxUnconfined, nil
	case "read-only", "readonly":
		return SandboxReadOnly, nil
	case "workspace-write":
		return SandboxWorkspaceWrite, nil
	default:
		return "", fmt.Errorf("unsupported sandbox mode %q (expected unconfined, read-only, or workspace-write)", raw)
	}
}

// ConfineCommand prepares an *exec.Cmd enforcing policy. For read-only or workspace-write
// modes, execution fails closed with ErrSandboxUnavailable if confinement cannot be applied.
func ConfineCommand(ctx context.Context, policy SandboxPolicy, binPath string, args ...string) (*exec.Cmd, error) {
	if strings.TrimSpace(binPath) == "" {
		return nil, fmt.Errorf("command binary path cannot be empty")
	}
	mode, err := ParseSandboxMode(string(policy.Mode))
	if err != nil {
		return nil, err
	}
	policy.Mode = mode

	if mode == SandboxUnconfined {
		cmd := exec.CommandContext(ctx, binPath, args...)
		if wd := strings.TrimSpace(policy.WorkDir); wd != "" {
			cmd.Dir = wd
		}
		return cmd, nil
	}

	return osConfineCommand(ctx, policy, binPath, args...)
}

// ProbeSandbox inspects whether an OS sandbox backend is available on the current machine.
func ProbeSandbox() SandboxCapabilities {
	return osProbeSandbox()
}

func resolveWritablePaths(policy SandboxPolicy) (writePaths []string, workDir string, err error) {
	rawWD := strings.TrimSpace(policy.WorkDir)
	if rawWD != "" {
		if err := validateSandboxPath(rawWD); err != nil {
			return nil, "", fmt.Errorf("sandbox workdir: %w", err)
		}
		workDir, err = resolvePathBestEffort(rawWD)
		if err != nil {
			return nil, "", fmt.Errorf("resolve sandbox workdir: %w", err)
		}
	} else if cwd, cwdErr := os.Getwd(); cwdErr == nil {
		workDir, _ = resolvePathBestEffort(cwd)
	}

	if policy.Mode != SandboxWorkspaceWrite {
		return nil, workDir, nil
	}

	seen := make(map[string]bool)
	addPath := func(p string) error {
		p = strings.TrimSpace(p)
		if p == "" {
			return nil
		}
		if err := validateSandboxPath(p); err != nil {
			return err
		}
		resolved, err := resolvePathBestEffort(p)
		if err != nil {
			return err
		}
		if !seen[resolved] {
			seen[resolved] = true
			writePaths = append(writePaths, resolved)
		}
		return nil
	}

	if workDir != "" {
		seen[workDir] = true
		writePaths = append(writePaths, workDir)
	}
	for _, wp := range policy.WritePaths {
		if err := addPath(wp); err != nil {
			return nil, "", fmt.Errorf("sandbox write_path %q: %w", wp, err)
		}
	}
	return writePaths, workDir, nil
}

func resolvePathBestEffort(p string) (string, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		return resolved, nil
	}
	parent := filepath.Dir(abs)
	if resolvedParent, err := filepath.EvalSymlinks(parent); err == nil {
		return filepath.Join(resolvedParent, filepath.Base(abs)), nil
	}
	return abs, nil
}

func validateSandboxPath(p string) error {
	if strings.ContainsAny(p, "\x00\r\n") {
		return fmt.Errorf("path contains forbidden control characters")
	}
	return nil
}
