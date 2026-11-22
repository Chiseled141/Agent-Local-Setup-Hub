package platform

import (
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
	Arch       string              `json:"arch" yaml:"arch"`
	Hostname   string              `json:"hostname" yaml:"hostname"`
	HomeDir    string              `json:"home_dir" yaml:"home_dir"`
	ConfigDir  string              `json:"config_dir" yaml:"config_dir"`
	DataDir    string              `json:"data_dir" yaml:"data_dir"`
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
	ClaudeConfigPath() (string, error)
	CodexConfigPath() (string, error)
	GeminiConfigPath() (string, error)
	ClaudeRulesPath() (string, error)
	CodexRulesPath() (string, error)
	GeminiRulesPath() (string, error)
	ScanEnvironment() (*EnvReport, error)
	LookPath(bin string) (string, bool)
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
	home, err := a.HomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".gemini", "GEMINI.md"), nil
}

func (a *defaultAdapter) LookPath(bin string) (string, bool) {
	p, err := exec.LookPath(bin)
	if err != nil {
		return "", false
	}
	return p, true
}

var defaultProbes = map[string][]string{
	"agents":     {"claude", "codex", "gemini"},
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

	cats := make(map[string][]string, len(defaultProbes))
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

	return &EnvReport{
		OS:         runtime.GOOS,
		Arch:       runtime.GOARCH,
		Hostname:   host,
		HomeDir:    home,
		ConfigDir:  cfg,
		DataDir:    data,
		Categories: cats,
	}, nil
}
