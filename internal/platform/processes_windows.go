//go:build windows

package platform

import (
	"bytes"
	"context"
	"encoding/json"
	"os/exec"
	"strings"
	"time"
)

type winProcessEntry struct {
	ProcessId       int    `json:"ProcessId"`
	ParentProcessId int    `json:"ParentProcessId"`
	CommandLine     string `json:"CommandLine"`
	Name            string `json:"Name"`
}

func listRawProcesses(ctx context.Context) ([]rawProcess, error) {
	tctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	out, err := exec.CommandContext(
		tctx,
		"powershell",
		"-NoProfile",
		"-NonInteractive",
		"-Command",
		"Get-CimInstance Win32_Process | Select-Object ProcessId,ParentProcessId,CommandLine,Name | ConvertTo-Json -Compress",
	).Output()
	if err != nil {
		return nil, err
	}
	trimmed := bytes.TrimSpace(out)
	if len(trimmed) == 0 {
		return nil, nil
	}
	var entries []winProcessEntry
	if trimmed[0] == '[' {
		if err := json.Unmarshal(trimmed, &entries); err != nil {
			return nil, err
		}
	} else {
		var single winProcessEntry
		if err := json.Unmarshal(trimmed, &single); err != nil {
			return nil, err
		}
		entries = []winProcessEntry{single}
	}
	procs := make([]rawProcess, 0, len(entries))
	for _, e := range entries {
		cmd := strings.TrimSpace(e.CommandLine)
		if cmd == "" {
			cmd = strings.TrimSpace(e.Name)
		}
		if e.ProcessId <= 0 || cmd == "" {
			continue
		}
		procs = append(procs, rawProcess{
			PID:     e.ProcessId,
			PPID:    e.ParentProcessId,
			Command: cmd,
		})
	}
	return procs, nil
}

func resolveProcessCWDs(_ context.Context, _ []int) map[int]string {
	return nil
}
