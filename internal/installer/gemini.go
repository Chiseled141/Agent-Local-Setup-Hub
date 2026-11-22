package installer

import (
	"os"
	"os/exec"

	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/platform"
)

// GeminiAdapter manages MCP registration for Gemini CLI.
type GeminiAdapter struct{}

func (g *GeminiAdapter) Name() string { return "gemini" }

func (g *GeminiAdapter) ConfigPath(p platform.Adapter) (string, error) {
	return p.GeminiConfigPath()
}

func (g *GeminiAdapter) Detect(p platform.Adapter) (bool, string) {
	if bin, ok := p.LookPath("gemini"); ok {
		return true, bin
	}
	if cfg, err := p.GeminiConfigPath(); err == nil {
		if _, err := os.Stat(cfg); err == nil {
			return true, cfg
		}
	}
	return false, ""
}

func (g *GeminiAdapter) Install(p platform.Adapter, opts Options) (Result, error) {
	cfgPath, err := p.GeminiConfigPath()
	if err != nil {
		return Result{}, err
	}
	if opts.PreferCLI && !opts.DryRun {
		if bin, ok := p.LookPath("gemini"); ok {
			backupPath, _ := backupFile(p, g.Name(), cfgPath)
			cmd := exec.Command(bin, "mcp", "add", "-s", "user", "amb", opts.AmbBinary, "serve")
			if err := cmd.Run(); err == nil {
				return Result{
					Agent:      g.Name(),
					ConfigPath: cfgPath,
					BackupPath: backupPath,
					Method:     "cli",
					Action:     "installed",
					Message:    "registered via gemini mcp add",
				}, nil
			}
		}
	}
	return mergeJSONMCPConfig(p, g.Name(), cfgPath, opts.AmbBinary, opts.DryRun)
}

func (g *GeminiAdapter) Uninstall(p platform.Adapter, opts Options) (Result, error) {
	cfgPath, err := p.GeminiConfigPath()
	if err != nil {
		return Result{}, err
	}
	if opts.PreferCLI && !opts.DryRun {
		if bin, ok := p.LookPath("gemini"); ok {
			backupPath, _ := backupFile(p, g.Name(), cfgPath)
			cmd := exec.Command(bin, "mcp", "remove", "-s", "user", "amb")
			if err := cmd.Run(); err == nil {
				return Result{
					Agent:      g.Name(),
					ConfigPath: cfgPath,
					BackupPath: backupPath,
					Method:     "cli",
					Action:     "uninstalled",
					Message:    "removed via gemini mcp remove",
				}, nil
			}
		}
	}
	return removeJSONMCPConfig(p, g.Name(), cfgPath, opts.DryRun)
}
