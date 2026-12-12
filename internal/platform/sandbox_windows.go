//go:build windows

package platform

import (
	"context"
	"fmt"
	"os/exec"
)

func osConfineCommand(_ context.Context, _ SandboxPolicy, _ string, _ ...string) (*exec.Cmd, error) {
	return nil, fmt.Errorf("%w: native Windows process sandbox backend is not yet available", ErrSandboxUnavailable)
}

func osProbeSandbox() SandboxCapabilities {
	return SandboxCapabilities{
		OS:        "windows",
		Backend:   "none",
		Available: false,
		Detail:    "unconfined only (sandboxed mode fails closed on Windows)",
	}
}
