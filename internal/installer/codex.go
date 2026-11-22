package installer

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/pelletier/go-toml/v2"

	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/platform"
)

// CodexAdapter manages MCP registration for OpenAI Codex CLI (TOML config).
type CodexAdapter struct{}

func (c *CodexAdapter) Name() string { return "codex" }

func (c *CodexAdapter) ConfigPath(p platform.Adapter) (string, error) {
	return p.CodexConfigPath()
}

func (c *CodexAdapter) Detect(p platform.Adapter) (bool, string) {
	if bin, ok := p.LookPath("codex"); ok {
		return true, bin
	}
	if cfg, err := p.CodexConfigPath(); err == nil {
		if _, err := os.Stat(cfg); err == nil {
			return true, cfg
		}
	}
	return false, ""
}

func (c *CodexAdapter) Install(p platform.Adapter, opts Options) (Result, error) {
	cfgPath, err := p.CodexConfigPath()
	if err != nil {
		return Result{}, err
	}
	if opts.PreferCLI && !opts.DryRun {
		if bin, ok := p.LookPath("codex"); ok {
			backupPath, _ := backupFile(p, c.Name(), cfgPath)
			cmd := exec.Command(bin, "mcp", "add", "amb", "--", opts.AmbBinary, "serve")
			if err := cmd.Run(); err == nil {
				return Result{
					Agent:      c.Name(),
					ConfigPath: cfgPath,
					BackupPath: backupPath,
					Method:     "cli",
					Action:     "installed",
					Message:    "registered via codex mcp add",
				}, nil
			}
		}
	}

	existingBytes, err := os.ReadFile(cfgPath)
	if err != nil && !os.IsNotExist(err) {
		return Result{}, err
	}
	existing := string(existingBytes)

	// Validate existing TOML before modifying so we never corrupt a broken file silently.
	if strings.TrimSpace(existing) != "" {
		var check map[string]any
		if err := toml.Unmarshal(existingBytes, &check); err != nil {
			return Result{}, fmt.Errorf("parse existing TOML %s: %w", cfgPath, err)
		}
	}

	section := fmt.Sprintf("[mcp_servers.amb]\ncommand = %s\nargs = [\"serve\"]\n", strconv.Quote(opts.AmbBinary))
	updated := upsertTOMLSection(existing, "[mcp_servers.amb]", section)

	// Sanity-check the resulting TOML.
	var checkOut map[string]any
	if err := toml.Unmarshal([]byte(updated), &checkOut); err != nil {
		return Result{}, fmt.Errorf("generated invalid TOML: %w", err)
	}

	if opts.DryRun {
		return Result{
			Agent:      c.Name(),
			ConfigPath: cfgPath,
			Method:     "dry-run",
			Action:     "dry-run",
			Message:    fmt.Sprintf("would merge [mcp_servers.amb] -> %s serve into %s", opts.AmbBinary, cfgPath),
		}, nil
	}

	backupPath, err := backupFile(p, c.Name(), cfgPath)
	if err != nil {
		return Result{}, err
	}
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
		return Result{}, err
	}
	if err := writeAtomic(cfgPath, []byte(updated), 0o600); err != nil {
		return Result{}, err
	}

	return Result{
		Agent:      c.Name(),
		ConfigPath: cfgPath,
		BackupPath: backupPath,
		Method:     "config-merge",
		Action:     "installed",
		Message:    "merged [mcp_servers.amb] while preserving comments and other sections",
	}, nil
}

func (c *CodexAdapter) Uninstall(p platform.Adapter, opts Options) (Result, error) {
	cfgPath, err := p.CodexConfigPath()
	if err != nil {
		return Result{}, err
	}
	if opts.PreferCLI && !opts.DryRun {
		if bin, ok := p.LookPath("codex"); ok {
			backupPath, _ := backupFile(p, c.Name(), cfgPath)
			cmd := exec.Command(bin, "mcp", "remove", "amb")
			if err := cmd.Run(); err == nil {
				return Result{
					Agent:      c.Name(),
					ConfigPath: cfgPath,
					BackupPath: backupPath,
					Method:     "cli",
					Action:     "uninstalled",
					Message:    "removed via codex mcp remove",
				}, nil
			}
		}
	}

	existingBytes, err := os.ReadFile(cfgPath)
	if err != nil {
		if os.IsNotExist(err) {
			return Result{Agent: c.Name(), ConfigPath: cfgPath, Method: "config-merge", Action: "unchanged"}, nil
		}
		return Result{}, err
	}
	updated, removed := removeTOMLSection(string(existingBytes), "[mcp_servers.amb]")
	if !removed {
		return Result{Agent: c.Name(), ConfigPath: cfgPath, Method: "config-merge", Action: "unchanged"}, nil
	}
	if opts.DryRun {
		return Result{
			Agent:      c.Name(),
			ConfigPath: cfgPath,
			Method:     "dry-run",
			Action:     "dry-run",
			Message:    fmt.Sprintf("would remove [mcp_servers.amb] from %s", cfgPath),
		}, nil
	}
	backupPath, err := backupFile(p, c.Name(), cfgPath)
	if err != nil {
		return Result{}, err
	}
	if err := writeAtomic(cfgPath, []byte(updated), 0o600); err != nil {
		return Result{}, err
	}
	return Result{
		Agent:      c.Name(),
		ConfigPath: cfgPath,
		BackupPath: backupPath,
		Method:     "config-merge",
		Action:     "uninstalled",
		Message:    "removed [mcp_servers.amb]",
	}, nil
}

// upsertTOMLSection replaces an existing [header] table block or appends it,
// leaving all comments and other tables untouched.
func upsertTOMLSection(content, header, replacement string) string {
	lines := strings.Split(content, "\n")
	start, end := findTOMLSectionBounds(lines, header)
	if start != -1 {
		repLines := strings.Split(strings.TrimRight(replacement, "\n"), "\n")
		out := make([]string, 0, len(lines))
		out = append(out, lines[:start]...)
		out = append(out, repLines...)
		if end < len(lines) {
			out = append(out, "")
			out = append(out, lines[end:]...)
		}
		return strings.TrimRight(strings.Join(out, "\n"), "\n") + "\n"
	}
	if strings.TrimSpace(content) == "" {
		return replacement
	}
	return strings.TrimRight(content, "\n") + "\n\n" + replacement
}

func removeTOMLSection(content, header string) (string, bool) {
	lines := strings.Split(content, "\n")
	start, end := findTOMLSectionBounds(lines, header)
	if start == -1 {
		return content, false
	}
	out := make([]string, 0, len(lines))
	out = append(out, lines[:start]...)
	out = append(out, lines[end:]...)
	cleaned := strings.TrimSpace(strings.Join(out, "\n"))
	if cleaned == "" {
		return "", true
	}
	return cleaned + "\n", true
}

func findTOMLSectionBounds(lines []string, header string) (int, int) {
	start := -1
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == header {
			start = i
			continue
		}
		if start != -1 && strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") {
			return start, i
		}
	}
	if start != -1 {
		return start, len(lines)
	}
	return -1, -1
}
