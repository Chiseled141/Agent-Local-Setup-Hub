package platform

import (
	"context"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
)

// EnvReport holds machine-local system info and detected tools by category.
// It is rebuilt per computer and never exported in portable configs.
type EnvReport struct {
	OS         string              `json:"os" yaml:"os"`
	OSName     string              `json:"os_name,omitempty" yaml:"os_name,omitempty"`
	OSVersion  string              `json:"os_version,omitempty" yaml:"os_version,omitempty"`
	Arch       string              `json:"arch" yaml:"arch"`
	CPU        string              `json:"cpu,omitempty" yaml:"cpu,omitempty"`
	Hostname   string              `json:"hostname" yaml:"hostname"`
	HomeDir    string              `json:"home_dir" yaml:"home_dir"`
	ConfigDir  string              `json:"config_dir" yaml:"config_dir"`
	DataDir    string              `json:"data_dir" yaml:"data_dir"`
	AgentCLIs  []AgentCLI          `json:"agent_clis" yaml:"agent_clis"`
	Categories map[string][]string `json:"categories" yaml:"categories"`
}

// Adapter encapsulates all OS-specific paths and discovery logic.
type Adapter interface {
	OS() string
	HomeDir() (string, error)
	ConfigDir() (string, error)
	DataDir() (string, error)
	BackupDir() (string, error)
	AuditLogPath() (string, error)
	MemoryPath() (string, error)
	ApprovalsPath() (string, error)
	ProjectsPath() (string, error)
	ClaudeConfigPath() (string, error)
	CodexConfigPath() (string, error)
	GeminiConfigPath() (string, error)
	OpenCodeConfigPath() (string, error)
	HermesConfigPath() (string, error)
	ClaudeRulesPath() (string, error)
	CodexRulesPath() (string, error)
	GeminiRulesPath() (string, error)
	OpenCodeRulesPath() (string, error)
	HermesRulesPath() (string, error)
	SkillsDir() (string, error)
	PluginsDir() (string, error)
	ClaudeSkillsDir() (string, error)
	CodexSkillsDir() (string, error)
	GeminiSkillsDir() (string, error)
	OpenCodeSkillsDir() (string, error)
	HermesSkillsDir() (string, error)
	SharedSkillsDir() (string, error)
	ScanEnvironment() (*EnvReport, error)
	ListRunningAgents(ctx context.Context) ([]RunningAgent, error)
	LookPath(bin string) (string, bool)
	AppInstalled(appName string) (string, bool)
}

type defaultAdapter struct {
	homeOverride   string
	configOverride string
}

// New returns the OS adapter for the current system.
func New() Adapter {
	return &defaultAdapter{}
}

// NewWithBase returns an adapter rooted at a custom directory (useful for tests).
func NewWithBase(homeDir, configDir string) Adapter {
	return &defaultAdapter{
		homeOverride:   homeDir,
		configOverride: configDir,
	}
}

func (a *defaultAdapter) OS() string {
	return runtime.GOOS
}

func (a *defaultAdapter) HomeDir() (string, error) {
	if a.homeOverride != "" {
		return a.homeOverride, nil
	}
	return os.UserHomeDir()
}

func (a *defaultAdapter) ConfigDir() (string, error) {
	if a.configOverride != "" {
		return a.configOverride, nil
	}
	if envDir := os.Getenv("AMB_CONFIG_DIR"); envDir != "" {
		return envDir, nil
	}
	return osConfigDir()
}

func (a *defaultAdapter) DataDir() (string, error) {
	if a.configOverride != "" {
		return filepath.Join(a.configOverride, "data"), nil
	}
	if envDir := os.Getenv("AMB_CONFIG_DIR"); envDir != "" {
		return filepath.Join(envDir, "data"), nil
	}
	return osDataDir()
}

func (a *defaultAdapter) BackupDir() (string, error) {
	dataDir, err := a.DataDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dataDir, "backups"), nil
}

func (a *defaultAdapter) AuditLogPath() (string, error) {
	dataDir, err := a.DataDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dataDir, "audit.jsonl"), nil
}

func (a *defaultAdapter) MemoryPath() (string, error) {
	dataDir, err := a.DataDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dataDir, "memory.json"), nil
}

func (a *defaultAdapter) ApprovalsPath() (string, error) {
	dataDir, err := a.DataDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dataDir, "approvals.json"), nil
}

func (a *defaultAdapter) ProjectsPath() (string, error) {
	dataDir, err := a.DataDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dataDir, "projects.json"), nil
}

func (a *defaultAdapter) ClaudeConfigPath() (string, error) {
	home, err := a.HomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".claude.json"), nil
}

func (a *defaultAdapter) CodexConfigPath() (string, error) {
	home, err := a.HomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".codex", "config.toml"), nil
}

func (a *defaultAdapter) GeminiConfigPath() (string, error) {
	home, err := a.HomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".gemini", "settings.json"), nil
}

func (a *defaultAdapter) OpenCodeConfigPath() (string, error) {
	return a.homeSubpath(".config", "opencode", "opencode.json")
}

func (a *defaultAdapter) hermesHomeDir() (string, error) {
	if a.homeOverride != "" {
		return filepath.Join(a.homeOverride, ".hermes"), nil
	}
	if env := os.Getenv("HERMES_HOME"); env != "" {
		return env, nil
	}
	home, err := a.HomeDir()
	if err != nil {
		return "", err
	}
	return osHermesHomeDir(home), nil
}

func (a *defaultAdapter) HermesConfigPath() (string, error) {
	dir, err := a.hermesHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "config.yaml"), nil
}

func (a *defaultAdapter) ClaudeRulesPath() (string, error) {
	home, err := a.HomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".claude", "CLAUDE.md"), nil
}

func (a *defaultAdapter) CodexRulesPath() (string, error) {
	home, err := a.HomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".codex", "AGENTS.md"), nil
}

func (a *defaultAdapter) GeminiRulesPath() (string, error) {
	return a.homeSubpath(".gemini", "GEMINI.md")
}

func (a *defaultAdapter) OpenCodeRulesPath() (string, error) {
	return a.homeSubpath(".config", "opencode", "AGENTS.md")
}

func (a *defaultAdapter) HermesRulesPath() (string, error) {
	dir, err := a.hermesHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "SOUL.md"), nil
}

func (a *defaultAdapter) homeSubpath(parts ...string) (string, error) {
	home, err := a.HomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(append([]string{home}, parts...)...), nil
}

// SkillsDir returns the hub's managed local skills directory inside DataDir.
func (a *defaultAdapter) SkillsDir() (string, error) {
	dataDir, err := a.DataDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dataDir, "skills"), nil
}

// PluginsDir returns the hub's managed local plugins directory inside DataDir.
func (a *defaultAdapter) PluginsDir() (string, error) {
	dataDir, err := a.DataDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dataDir, "plugins"), nil
}

// ClaudeSkillsDir returns Claude Code's user skills directory.
func (a *defaultAdapter) ClaudeSkillsDir() (string, error) {
	return a.homeSubpath(".claude", "skills")
}

// CodexSkillsDir returns Codex CLI's user skills directory.
func (a *defaultAdapter) CodexSkillsDir() (string, error) {
	return a.homeSubpath(".codex", "skills")
}

// GeminiSkillsDir returns Gemini CLI's user skills directory.
func (a *defaultAdapter) GeminiSkillsDir() (string, error) {
	return a.homeSubpath(".gemini", "skills")
}

// OpenCodeSkillsDir returns OpenCode's user skills directory.
func (a *defaultAdapter) OpenCodeSkillsDir() (string, error) {
	return a.homeSubpath(".config", "opencode", "skills")
}

// HermesSkillsDir returns Hermes Agent's user skills directory.
func (a *defaultAdapter) HermesSkillsDir() (string, error) {
	dir, err := a.hermesHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "skills"), nil
}

// SharedSkillsDir returns the cross-agent shared skills directory (~/.agents/skills).
func (a *defaultAdapter) SharedSkillsDir() (string, error) {
	return a.homeSubpath(".agents", "skills")
}

// CodexControlSocket is the default local endpoint used by codex app-server --listen unix://.
func CodexControlSocket(adapter Adapter) (string, error) {
	base := os.Getenv("CODEX_HOME")
	if base == "" {
		home, err := adapter.HomeDir()
		if err != nil {
			return "", err
		}
		base = filepath.Join(home, ".codex")
	}
	return filepath.Join(base, "app-server-control", "app-server-control.sock"), nil
}

// LocalSocketDialer connects a WebSocket client only to the selected local socket.
func LocalSocketDialer(path string) func(context.Context, string, string) (net.Conn, error) {
	return func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", path)
	}
}

// DesktopCLIPath finds the MCP server binary distributed with the desktop app,
// falling back to a separately installed CLI on the machine.
func DesktopCLIPath(adapter Adapter) (string, error) {
	if exe, err := os.Executable(); err == nil {
		if cli, err := exec.LookPath(filepath.Join(filepath.Dir(exe), "amb")); err == nil {
			return cli, nil
		}
	}
	if cli, ok := adapter.LookPath("amb"); ok {
		return filepath.Abs(cli)
	}
	return "", errors.New("install the amb CLI before registering an agent")
}

func (a *defaultAdapter) LookPath(bin string) (string, bool) {
	if bin == "" {
		return "", false
	}
	if p, err := exec.LookPath(bin); err == nil {
		return p, true
	}
	if a.homeOverride == "" {
		for _, dir := range osExtraBinDirs() {
			cand := filepath.Join(dir, bin)
			if info, err := os.Stat(cand); err == nil && !info.IsDir() && info.Mode()&0o111 != 0 {
				return cand, true
			}
		}
	}
	return "", false
}

func (a *defaultAdapter) AppInstalled(appName string) (string, bool) {
	if a.homeOverride != "" {
		return "", false
	}
	return osAppInstalled(appName)
}

var defaultProbes = map[string][]string{
	"languages":  {"go", "python3", "python", "node", "npm", "pnpm", "bun", "rustc", "cargo", "java", "ruby", "dotnet"},
	"vcs":        {"git", "gh", "glab", "jj"},
	"containers": {"docker", "podman", "kubectl", "helm"},
	"editors":    {"code", "cursor", "nvim", "vim", "zed"},
	"utilities":  {"rg", "fd", "jq", "fzf", "curl", "make", "cmake", "sqlite3"},
}

func (a *defaultAdapter) ScanEnvironment() (*EnvReport, error) {
	home, _ := a.HomeDir()
	cfg, _ := a.ConfigDir()
	data, _ := a.DataDir()
	host, _ := os.Hostname()

	agents := make([]AgentCLI, 0)
	cats := make(map[string][]string, len(defaultProbes)+1)
	cats["agents"] = []string{}
	for _, cli := range ScanAgentCLIs(a) {
		if cli.Path == "" {
			continue
		}
		agents = append(agents, cli)
		cats["agents"] = append(cats["agents"], cli.Command)
	}
	sort.Strings(cats["agents"])
	for cat, bins := range defaultProbes {
		found := make([]string, 0)
		for _, bin := range bins {
			if _, ok := a.LookPath(bin); ok {
				found = append(found, bin)
			}
		}
		sort.Strings(found)
		cats[cat] = found
	}

	// Merge OS-specific desktop/app detections if any.
	for cat, extra := range osExtraApps() {
		if len(extra) == 0 {
			continue
		}
		existing := make(map[string]struct{}, len(cats[cat]))
		for _, item := range cats[cat] {
			existing[item] = struct{}{}
		}
		for _, item := range extra {
			if _, ok := existing[item]; !ok {
				cats[cat] = append(cats[cat], item)
			}
		}
		sort.Strings(cats[cat])
	}

	osName, osVersion, cpu := osPlatformDetails()

	return &EnvReport{
		OS:         runtime.GOOS,
		OSName:     osName,
		OSVersion:  osVersion,
		Arch:       runtime.GOARCH,
		CPU:        cpu,
		Hostname:   host,
		HomeDir:    home,
		ConfigDir:  cfg,
		DataDir:    data,
		AgentCLIs:  agents,
		Categories: cats,
	}, nil
}
