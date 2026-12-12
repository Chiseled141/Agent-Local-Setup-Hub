//go:build darwin

package platform

import (
	"context"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

func listRawProcesses(ctx context.Context) ([]rawProcess, error) {
	tctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(tctx, "ps", "-axo", "pid=,ppid=,command=").Output()
	if err != nil {
		return nil, err
	}
	return parseUnixPSOutput(string(out)), nil
}

func resolveProcessCWDs(ctx context.Context, pids []int) map[int]string {
	if len(pids) == 0 {
		return nil
	}
	parts := make([]string, 0, len(pids))
	for _, pid := range pids {
		if pid > 0 {
			parts = append(parts, strconv.Itoa(pid))
		}
	}
	if len(parts) == 0 {
		return nil
	}
	tctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	// lsof exits non-zero if any single PID is unreadable; parse partial output anyway.
	out, _ := exec.CommandContext(tctx, "lsof", "-a", "-d", "cwd", "-Fn", "-p", strings.Join(parts, ",")).Output()
	return parseLsofCwdOutput(string(out))
}
