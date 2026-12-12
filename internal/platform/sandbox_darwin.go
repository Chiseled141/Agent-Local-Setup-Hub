//go:build darwin

package platform

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
)

var sandboxExecLookup = exec.LookPath

func findSandboxExec() (string, bool) {
	if p, err := sandboxExecLookup("sandbox-exec"); err == nil && p != "" {
		return p, true
	}
	if p, err := sandboxExecLookup("/usr/bin/sandbox-exec"); err == nil && p != "" {
		return p, true
	}
	return "", false
}

func buildSeatbeltProfile(policy SandboxPolicy) (string, error) {
	writePaths, _, err := resolveWritablePaths(policy)
	if err != nil {
		return "", err
	}

	var b strings.Builder
	b.WriteString("(version 1)\n")
	b.WriteString("(allow default)\n")
	b.WriteString("(deny file-write*)\n")
	b.WriteString("(allow file-write* (literal \"/dev/null\") (literal \"/dev/dtracehelper\"))\n")

	if !policy.AllowNetwork {
		b.WriteString("(deny network-outbound (remote ip))\n")
		b.WriteString("(deny network-inbound (remote ip))\n")
	}

	if policy.Mode == SandboxWorkspaceWrite {
		for _, wp := range writePaths {
			b.WriteString("(allow file-write* (subpath ")
			b.WriteString(sbplQuote(wp))
			b.WriteString("))\n")
		}
	}

	return b.String(), nil
}

func sbplQuote(s string) string {
	escaped := strings.ReplaceAll(s, `\`, `\\`)
	escaped = strings.ReplaceAll(escaped, `"`, `\"`)
	return `"` + escaped + `"`
}

func osConfineCommand(ctx context.Context, policy SandboxPolicy, binPath string, args ...string) (*exec.Cmd, error) {
	sandboxExec, ok := findSandboxExec()
	if !ok {
		return nil, fmt.Errorf("%w: sandbox-exec not found on macOS", ErrSandboxUnavailable)
	}
	profile, err := buildSeatbeltProfile(policy)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrSandboxUnavailable, err)
	}

	wrappedArgs := make([]string, 0, 4+len(args))
	wrappedArgs = append(wrappedArgs, "-p", profile, "--", binPath)
	wrappedArgs = append(wrappedArgs, args...)

	cmd := exec.CommandContext(ctx, sandboxExec, wrappedArgs...)
	if wd := strings.TrimSpace(policy.WorkDir); wd != "" {
		cmd.Dir = wd
	}
	return cmd, nil
}

func osProbeSandbox() SandboxCapabilities {
	p, ok := findSandboxExec()
	if !ok {
		return SandboxCapabilities{
			OS:        "darwin",
			Backend:   "seatbelt",
			Available: false,
			Detail:    "sandbox-exec binary not found",
		}
	}
	return SandboxCapabilities{
		OS:        "darwin",
		Backend:   "seatbelt",
		Available: true,
		Detail:    fmt.Sprintf("macOS Seatbelt available (%s)", p),
	}
}
