//go:build linux

package platform

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
)

var bwrapLookup = exec.LookPath

func osConfineCommand(ctx context.Context, policy SandboxPolicy, binPath string, args ...string) (*exec.Cmd, error) {
	bwrapBin, err := bwrapLookup("bwrap")
	if err != nil || bwrapBin == "" {
		return nil, fmt.Errorf("%w: bwrap (bubblewrap) not found in PATH", ErrSandboxUnavailable)
	}

	writePaths, workDir, err := resolveWritablePaths(policy)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrSandboxUnavailable, err)
	}

	bwrapArgs := []string{
		"--ro-bind", "/", "/",
		"--dev", "/dev",
		"--proc", "/proc",
		"--tmpfs", "/tmp",
	}
	if !policy.AllowNetwork {
		bwrapArgs = append(bwrapArgs, "--unshare-net")
	}
	if policy.Mode == SandboxWorkspaceWrite {
		for _, wp := range writePaths {
			bwrapArgs = append(bwrapArgs, "--bind", wp, wp)
		}
	}
	if strings.TrimSpace(policy.WorkDir) != "" && workDir != "" {
		bwrapArgs = append(bwrapArgs, "--chdir", workDir)
	}
	bwrapArgs = append(bwrapArgs, "--", binPath)
	bwrapArgs = append(bwrapArgs, args...)

	cmd := exec.CommandContext(ctx, bwrapBin, bwrapArgs...)
	if wd := strings.TrimSpace(policy.WorkDir); wd != "" {
		cmd.Dir = wd
	}
	return cmd, nil
}

func osProbeSandbox() SandboxCapabilities {
	p, err := bwrapLookup("bwrap")
	if err != nil || p == "" {
		return SandboxCapabilities{
			OS:        "linux",
			Backend:   "bwrap",
			Available: false,
			Detail:    "bubblewrap (bwrap) not found in PATH",
		}
	}
	return SandboxCapabilities{
		OS:        "linux",
		Backend:   "bwrap",
		Available: true,
		Detail:    fmt.Sprintf("Linux bubblewrap available (%s)", p),
	}
}
