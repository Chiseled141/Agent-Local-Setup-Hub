package installer

import (
	"os"
	"os/exec"

	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/platform"
)

// ClaudeAdapter manages MCP registration for Claude Code.
type ClaudeAdapter struct{}

func (c *ClaudeAdapter) Name() string { return "claude" }

func (c *ClaudeAdapter) ConfigPath(p platform.Adapter) (string, error) {
	return p.ClaudeConfigPath()
}

func (c *ClaudeAdapter) Detect(p platform.Adapter) (bool, string) {
	if bin, ok := p.LookPath("claude"); ok {
		return true, bin
	}
	if cfg, err := p.ClaudeConfigPath(); err == nil {
		if _, err := os.Stat(cfg); err == nil {
			return true, cfg
		}
	}
	return false, ""
}

func (c *ClaudeAdapter) Install(p platform.Adapter, opts Options) (Result, error) {
	cfgPath, err := p.ClaudeConfigPath()
	if err != nil {
		return Result{}, err
	}
	if opts.PreferCLI && !opts.DryRun {
		if bin, ok := p.LookPath("claude"); ok {
			backupPath, _ := backupFile(p, c.Name(), cfgPath)
			cmd := exec.Command(bin, "mcp", "add", "--scope", "user", "amb", "--", opts.AmbBinary, "serve")
			if err := cmd.Run(); err == nil {
				return Result{
					Agent:      c.Name(),
					ConfigPath: cfgPath,
					BackupPath: backupPath,
					Method:     "cli",
					Action:     "installed",
					Message:    "registered via claude mcp add",
				}, nil
			}
		}
	}
	return mergeJSONMCPConfig(p, c.Name(), cfgPath, opts.AmbBinary, opts.DryRun)
}

func (c *ClaudeAdapter) Uninstall(p platform.Adapter, opts Options) (Result, error) {
	cfgPath, err := p.ClaudeConfigPath()
	if err != nil {
		return Result{}, err
	}
	if opts.PreferCLI && !opts.DryRun {
		if bin, ok := p.LookPath("claude"); ok {
			backupPath, _ := backupFile(p, c.Name(), cfgPath)
			cmd := exec.Command(bin, "mcp", "remove", "--scope", "user", "amb")
			if err := cmd.Run(); err == nil {
				return Result{
					Agent:      c.Name(),
					ConfigPath: cfgPath,
					BackupPath: backupPath,
					Method:     "cli",
					Action:     "uninstalled",
					Message:    "removed via claude mcp remove",
				}, nil
			}
		}
	}
	return removeJSONMCPConfig(p, c.Name(), cfgPath, opts.DryRun)
}
