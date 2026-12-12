//go:build linux

package platform

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"time"
)

func listRawProcesses(ctx context.Context) ([]rawProcess, error) {
	tctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(tctx, "ps", "-axo", "pid=,ppid=,args=").Output()
	if err != nil {
		return nil, err
	}
	return parseUnixPSOutput(string(out)), nil
}

func resolveProcessCWDs(_ context.Context, pids []int) map[int]string {
	if len(pids) == 0 {
		return nil
	}
	cwds := make(map[int]string, len(pids))
	for _, pid := range pids {
		if pid <= 0 {
			continue
		}
		if target, err := os.Readlink(fmt.Sprintf("/proc/%d/cwd", pid)); err == nil && target != "" {
			cwds[pid] = target
		}
	}
	return cwds
}
