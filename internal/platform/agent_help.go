package platform

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// AgentGuide is documentation from the local installation, never an instruction
// to run the commands described by the CLI.
type AgentGuide struct {
	Agent     string   `json:"agent"`
	Command   string   `json:"command"`
	Topics    []string `json:"topics"`
	Help      string   `json:"help"`
	Truncated bool     `json:"truncated,omitempty"`
}

// Fixed routes only. See docs/cli-guides.md for the upstream references.
var guideTopics = map[string][]string{
	"gemini":        {"extensions", "hooks", "mcp", "models", "skills"},
	"kimi-cli":      {"mcp"},
	"goose":         {"session"},
	"crush":         {"projects", "session", "stats"},
	"cursor":        {"mcp"},
	"opencode":      {"acp", "api", "debug", "mcp", "mini", "models", "plugin", "run"},
	"hermes":        {"skills", "tools"},
	"kilocode":      {"acp", "mcp", "models", "profile"},
	"openclaw":      {"agents", "config", "models", "plugins", "sessions", "skills"},
	"githubcopilot": {"config", "environment", "logging", "permissions"},
	"kiro":          {"all"},
	"cline":         {"config", "history", "mcp"},
	"droid":         {"exec"},
	"pi":            {"config", "list", "mcp"},
	"oz":            {"agent run", "mcp"},
	"codex":         {"agents", "app-server", "completion", "exec", "features", "fork", "mcp", "mcp add", "mcp list", "plugin", "queue", "resume", "review", "sandbox"},
	"antigravity":   {"acp", "agents", "conversations", "mcp", "models", "plugin", "remote-control"},
	"qoder":         {"agents", "hooks", "mcp", "mcp add", "mcp list", "plugins", "skills"},
	"claude":        {"agents", "mcp", "mcp add", "mcp list", "plugin"},
}

func guideArgs(id, topic string) ([]string, error) {
	if topic == "" {
		if id == "oz" {
			return []string{"help"}, nil
		}
		return []string{"--help"}, nil
	}
	if !slices.Contains(guideTopics[id], topic) {
		return nil, errors.New("unsupported help topic; omit topic to list available guides")
	}
	words := strings.Fields(topic)
	switch id {
	case "kiro":
		return []string{"--help-all"}, nil
	case "codex", "antigravity", "githubcopilot", "kilocode", "oz", "crush":
		return append([]string{"help"}, words...), nil
	}
	return append(words, "--help"), nil
}

const guideLimit = 64 << 10

type guideBuffer struct {
	buf       bytes.Buffer
	truncated bool
}

func (b *guideBuffer) Write(data []byte) (int, error) {
	n := len(data)
	if remaining := guideLimit - b.buf.Len(); n > remaining {
		b.truncated = true
		data = data[:remaining]
	}
	_, err := b.buf.Write(data)
	return n, err
}

// ReadAgentGuide runs a fixed help query with a disposable home and no inherited
// credentials, project configuration, shell, pager or interactive input.
func ReadAgentGuide(ctx context.Context, p Adapter, agent, topic string) (*AgentGuide, error) {
	cli := LookupAgentCLI(p, agent)
	if cli.Path == "" || !filepath.IsAbs(cli.Path) {
		return nil, errors.New("agent CLI unavailable; use amb_env to find installed agent IDs")
	}
	args, err := guideArgs(cli.ID, topic)
	if err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp("", "amb-guide-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, cli.Path, args...)
	cmd.Dir = dir
	cmd.Env = []string{
		"HOME=" + dir, "USERPROFILE=" + dir, "APPDATA=" + dir, "LOCALAPPDATA=" + dir,
		"TMPDIR=" + dir, "TEMP=" + dir, "TMP=" + dir, "PATH=" + os.Getenv("PATH"),
		"NO_COLOR=1", "TERM=dumb", "CI=1", "LANG=C.UTF-8",
	}
	if root := os.Getenv("SystemRoot"); root != "" {
		cmd.Env = append(cmd.Env, "SystemRoot="+root)
	}
	cmd.WaitDelay = time.Second
	var stdout, stderr guideBuffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err = cmd.Run()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, fmt.Errorf("%s help failed: %w (installed versions can differ; omit topic for the overview)", cli.Command, err)
	}
	out := &stdout
	if len(bytes.TrimSpace(out.buf.Bytes())) == 0 {
		out = &stderr
	}
	if len(bytes.TrimSpace(out.buf.Bytes())) == 0 {
		return nil, errors.New("CLI returned no help text")
	}
	return &AgentGuide{
		Agent:     cli.ID,
		Command:   cli.Command + " " + strings.Join(args, " "),
		Topics:    cli.HelpTopics,
		Help:      strings.TrimSpace(out.buf.String()),
		Truncated: out.truncated,
	}, nil
}
