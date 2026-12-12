package installer

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/platform"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/registry"
)

// AgentStatus describes a detected AI coding harness or MCP client on this machine.
type AgentStatus struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Icon        string `json:"icon"`
	Mono        bool   `json:"mono"`
	Detected    bool   `json:"detected"`
	Registered  bool   `json:"registered"`
	Installable bool   `json:"installable"`
	Custom      bool   `json:"custom,omitempty"`
	Adoptable   bool   `json:"adoptable,omitempty"`
	Format      string `json:"format,omitempty"`
	MCPKey      string `json:"mcp_key,omitempty"`
	Binary      string `json:"binary,omitempty"`
	SkillsDir   string `json:"skills_dir,omitempty"`
	Status      string `json:"status"` // "registered", "detected", "not detected"
	Location    string `json:"location,omitempty"`
	ConfigPath  string `json:"config_path,omitempty"`
	Desc        string `json:"desc"`
}

type extraProbe struct {
	id         string
	name       string
	icon       string
	mono       bool
	bins       []string
	apps       []string
	cfgPaths   []string
	detectDirs []string
}

// Prefer a dedicated CLI to an editor launcher. Fall back to the launcher
// when only the desktop client is installed.
func (probe extraProbe) binary(p platform.Adapter, cli platform.AgentCLI) (string, string) {
	if cli.Path != "" {
		return cli.Command, cli.Path
	}
	for _, bin := range probe.bins {
		if path, ok := p.LookPath(bin); ok {
			return bin, path
		}
	}
	if cli.Command != "" {
		return cli.Command, ""
	}
	if len(probe.bins) > 0 {
		return probe.bins[0], ""
	}
	return "", ""
}

var extraHarnessProbes = []extraProbe{
	{
		id:         "zcode",
		name:       "ZCode",
		icon:       "/icons/zai.svg",
		mono:       true,
		bins:       []string{"zcode"},
		apps:       []string{"ZCode"},
		cfgPaths:   []string{filepath.Join(".zcode", "cli", "config.json")},
		detectDirs: []string{".zcode", filepath.Join("Library", "Application Support", "ZCode")},
	},
	{
		id:         "kilocode",
		name:       "Kilo Code",
		icon:       "/icons/kilocode.svg",
		mono:       true,
		cfgPaths:   []string{filepath.Join(".config", "kilo", "kilo.jsonc"), filepath.Join(".kilocode", "mcp.json"), filepath.Join("Library", "Application Support", "Code", "User", "globalStorage", "kilocode.kilo-code", "settings", "mcp_settings.json")},
		detectDirs: []string{filepath.Join(".config", "kilo"), ".kilocode"},
	},
	{
		id:         "dsh",
		name:       "DeepSeek Harness",
		icon:       "/icons/deepseek.svg",
		mono:       false,
		cfgPaths:   []string{filepath.Join(".dsh", "config.yaml"), filepath.Join(".config", "dsh", "config.yaml")},
		detectDirs: []string{".dsh", filepath.Join(".config", "dsh")},
	},
	{
		id:         "kiro",
		name:       "Kiro",
		icon:       "/icons/kiro.svg",
		mono:       false,
		bins:       []string{"kiro"},
		apps:       []string{"Kiro"},
		cfgPaths:   []string{filepath.Join(".kiro", "settings", "mcp.json")},
		detectDirs: []string{".kiro", filepath.Join("Library", "Application Support", "Kiro")},
	},
	{
		id:         "antigravity",
		name:       "Antigravity",
		icon:       "/icons/antigravity.svg",
		mono:       false,
		apps:       []string{"Antigravity"},
		cfgPaths:   []string{filepath.Join(".gemini", "antigravity", "mcp_config.json")},
		detectDirs: []string{filepath.Join(".gemini", "antigravity"), filepath.Join("Library", "Application Support", "Antigravity")},
	},
	{
		id:         "claude-desktop",
		name:       "Claude Desktop",
		icon:       "/icons/claude.svg",
		mono:       false,
		apps:       []string{"Claude"},
		cfgPaths:   []string{filepath.Join("Library", "Application Support", "Claude", "claude_desktop_config.json")},
		detectDirs: []string{filepath.Join("Library", "Application Support", "Claude")},
	},
	{
		id:         "cursor",
		name:       "Cursor",
		icon:       "/icons/cursor.svg",
		mono:       true,
		bins:       []string{"cursor"},
		apps:       []string{"Cursor"},
		cfgPaths:   []string{filepath.Join(".cursor", "mcp.json")},
		detectDirs: []string{".cursor", filepath.Join("Library", "Application Support", "Cursor")},
	},
	{
		id:         "windsurf",
		name:       "Windsurf",
		icon:       "/icons/windsurf.svg",
		mono:       true,
		bins:       []string{"windsurf"},
		apps:       []string{"Windsurf"},
		cfgPaths:   []string{filepath.Join(".codeium", "windsurf", "mcp_config.json")},
		detectDirs: []string{filepath.Join(".codeium", "windsurf")},
	},
	{
		id:         "zed",
		name:       "Zed",
		icon:       "/icons/zed.svg",
		mono:       false,
		bins:       []string{"zed"},
		apps:       []string{"Zed"},
		cfgPaths:   []string{filepath.Join(".config", "zed", "settings.json")},
		detectDirs: []string{filepath.Join(".config", "zed")},
	},
	{
		id:         "warp",
		name:       "Warp",
		icon:       "/icons/warp.svg",
		mono:       false,
		bins:       []string{"warp"},
		apps:       []string{"Warp"},
		cfgPaths:   []string{filepath.Join(".warp", "mcp_servers.json")},
		detectDirs: []string{".warp"},
	},
	{
		id:   "raycast",
		name: "Raycast",
		icon: "/icons/raycast.svg",
		mono: false,
		apps: []string{"Raycast"},
	},
	{
		id:         "neovim",
		name:       "Neovim",
		icon:       "/icons/neovim.svg",
		mono:       false,
		bins:       []string{"nvim"},
		cfgPaths:   []string{filepath.Join(".config", "nvim", "mcp.json")},
		detectDirs: []string{filepath.Join(".config", "nvim")},
	},
	{
		id:         "amp",
		name:       "Amp",
		icon:       "/icons/amp.svg",
		mono:       false,
		cfgPaths:   []string{filepath.Join(".config", "amp", "settings.json")},
		detectDirs: []string{filepath.Join(".config", "amp")},
	},
	{
		id:         "goose",
		name:       "Goose",
		icon:       "/icons/goose.svg",
		mono:       true,
		cfgPaths:   []string{filepath.Join(".config", "goose", "config.yaml")},
		detectDirs: []string{filepath.Join(".config", "goose")},
	},
	{
		id:         "qwen-code",
		name:       "Qwen Code",
		icon:       "/icons/qwen.svg",
		mono:       false,
		cfgPaths:   []string{filepath.Join(".qwen", "settings.json")},
		detectDirs: []string{".qwen"},
	},
	{
		id:         "kimi-cli",
		name:       "Kimi CLI",
		icon:       "/icons/kimi.svg",
		mono:       false,
		cfgPaths:   []string{filepath.Join(".kimi", "mcp.json")},
		detectDirs: []string{".kimi"},
	},
	{
		id:         "openhands",
		name:       "OpenHands",
		icon:       "/icons/openhands.svg",
		mono:       false,
		cfgPaths:   []string{filepath.Join(".openhands", "config.toml")},
		detectDirs: []string{".openhands"},
	},
	{
		id:         "cherrystudio",
		name:       "Cherry Studio",
		icon:       "/icons/cherrystudio.svg",
		mono:       false,
		apps:       []string{"Cherry Studio"},
		detectDirs: []string{filepath.Join("Library", "Application Support", "CherryStudio")},
	},
	{
		id:         "lmstudio",
		name:       "LM Studio",
		icon:       "/icons/lmstudio.svg",
		mono:       true,
		bins:       []string{"lms"},
		apps:       []string{"LM Studio"},
		cfgPaths:   []string{filepath.Join(".lmstudio", "mcp.json")},
		detectDirs: []string{".lmstudio"},
	},
	{
		id:         "openclaw",
		name:       "OpenClaw",
		icon:       "/icons/openclaw.svg",
		mono:       false,
		cfgPaths:   []string{filepath.Join(".openclaw", "config.json")},
		detectDirs: []string{".openclaw"},
	},
	{
		id:         "githubcopilot",
		name:       "GitHub Copilot",
		icon:       "/icons/githubcopilot.svg",
		mono:       true,
		cfgPaths:   []string{filepath.Join(".copilot", "mcp-config.json"), filepath.Join("Library", "Application Support", "Code", "User", "mcp.json")},
		detectDirs: []string{".copilot"},
	},
	{
		id:       "cline",
		name:     "Cline",
		icon:     "/icons/cline.svg",
		mono:     true,
		cfgPaths: []string{filepath.Join("Library", "Application Support", "Code", "User", "globalStorage", "saoudrizwan.claude-dev", "settings", "cline_mcp_settings.json")},
	},
	{
		id:       "roocode",
		name:     "Roo Code",
		icon:     "/icons/roocode.svg",
		mono:     true,
		cfgPaths: []string{filepath.Join("Library", "Application Support", "Code", "User", "globalStorage", "rooveterinaryinc.roo-cline", "settings", "mcp_settings.json")},
	},
	{
		id:         "junie",
		name:       "JetBrains Junie",
		icon:       "/icons/junie.svg",
		mono:       false,
		cfgPaths:   []string{filepath.Join(".junie", "mcp", "mcp.json")},
		detectDirs: []string{".junie"},
	},
	{
		id:       "jetbrains",
		name:     "JetBrains AI",
		icon:     "/icons/jetbrains.svg",
		mono:     true,
		apps:     []string{"IntelliJ IDEA", "GoLand", "WebStorm", "PyCharm", "Rider", "RustRover"},
		cfgPaths: []string{filepath.Join(".config", "JetBrains", "mcp.json")},
	},
	{
		id:         "mistral-vibe",
		name:       "Mistral Vibe",
		icon:       "/icons/mistral.svg",
		mono:       false,
		cfgPaths:   []string{filepath.Join(".vibe", "config.toml")},
		detectDirs: []string{".vibe"},
	},
	{
		id:         "qoder",
		name:       "Qoder",
		icon:       "/icons/qoder.svg",
		mono:       false,
		bins:       []string{"qoder"},
		apps:       []string{"Qoder"},
		cfgPaths:   []string{filepath.Join(".qoder", "mcp.json")},
		detectDirs: []string{".qoder"},
	},
	{
		id:         "trae",
		name:       "Trae",
		icon:       "/icons/trae.svg",
		mono:       false,
		bins:       []string{"trae"},
		apps:       []string{"Trae"},
		cfgPaths:   []string{filepath.Join(".trae", "mcp.json")},
		detectDirs: []string{".trae"},
	},
	{
		id:         "codebuddy",
		name:       "CodeBuddy",
		icon:       "/icons/codebuddy.svg",
		mono:       false,
		apps:       []string{"CodeBuddy"},
		cfgPaths:   []string{filepath.Join(".codebuddy", "mcp.json")},
		detectDirs: []string{".codebuddy"},
	},
	{
		id:         "zencoder",
		name:       "Zencoder",
		icon:       "/icons/zencoder.svg",
		mono:       false,
		bins:       []string{"zencoder"},
		cfgPaths:   []string{filepath.Join(".zencoder", "mcp.json")},
		detectDirs: []string{".zencoder"},
	},
	{
		id:         "commandcode",
		name:       "Command Code",
		icon:       "/icons/commandcode.svg",
		mono:       true,
		bins:       []string{"commandcode"},
		cfgPaths:   []string{filepath.Join(".commandcode", "mcp.json")},
		detectDirs: []string{".commandcode"},
	},
	{
		id:         "codegeex",
		name:       "CodeGeeX",
		icon:       "/icons/codegeex.svg",
		mono:       false,
		bins:       []string{"codegeex"},
		cfgPaths:   []string{filepath.Join(".codegeex", "mcp.json")},
		detectDirs: []string{".codegeex"},
	},
	{
		id:         "kwaipilot",
		name:       "KwaiPilot",
		icon:       "/icons/kwaipilot.svg",
		mono:       false,
		bins:       []string{"kwaipilot"},
		cfgPaths:   []string{filepath.Join(".kwaipilot", "mcp.json")},
		detectDirs: []string{".kwaipilot"},
	},
	{
		id:         "devin",
		name:       "Devin",
		icon:       "/icons/devin.svg",
		mono:       false,
		bins:       []string{"devin"},
		cfgPaths:   []string{filepath.Join(".devin", "mcp.json")},
		detectDirs: []string{".devin"},
	},
	{
		id:         "openwebui",
		name:       "Open WebUI",
		icon:       "/icons/openwebui.svg",
		mono:       true,
		bins:       []string{"open-webui"},
		cfgPaths:   []string{filepath.Join(".open-webui", "config.json")},
		detectDirs: []string{".open-webui"},
	},
	{
		id:         "lobehub",
		name:       "LobeChat",
		icon:       "/icons/lobehub.svg",
		mono:       false,
		apps:       []string{"LobeHub"},
		cfgPaths:   []string{filepath.Join(".lobehub", "mcp.json")},
		detectDirs: []string{".lobehub"},
	},
	{
		id:         "replit",
		name:       "Replit Agent",
		icon:       "/icons/replit.svg",
		mono:       false,
		apps:       []string{"Replit"},
		cfgPaths:   []string{filepath.Join(".replit", "mcp.json")},
		detectDirs: []string{".replit"},
	},
}

// DetectAll scans the local machine read-only for installed AI coding harnesses
// and whether amb is referenced in their MCP configuration.
func DetectAll(p platform.Adapter) []AgentStatus {
	return DetectAllWithCustom(p, nil)
}

// coreSources describes the same MCP sections for detection, doctor and import.
var coreSources = map[string]mcpDiscoverySource{
	"claude":   {platformName: "Claude Code", platformIcon: "/icons/claude.svg", format: "json", mcpKey: "mcpServers"},
	"codex":    {platformName: "Codex CLI", platformIcon: "/icons/codex.svg", format: "toml", mcpKey: "mcp_servers"},
	"gemini":   {platformName: "Gemini CLI", platformIcon: "/icons/gemini.svg", format: "json", mcpKey: "mcpServers"},
	"opencode": {platformName: "OpenCode", platformIcon: "/icons/opencode.svg", platformMono: true, format: "json", mcpKey: "mcp"},
	"hermes":   {platformName: "Hermes Agent", platformIcon: "/icons/hermesagent.svg", platformMono: true, format: "yaml", mcpKey: "mcp_servers"},
}

func coreSource(p platform.Adapter, ag AgentAdapter) mcpDiscoverySource {
	src := coreSources[ag.Name()]
	src.platformID = ag.Name()
	src.cfgPath, _ = ag.ConfigPath(p)
	return src
}

// DetectCore returns registration status for the built-in agent adapters.
func DetectCore(p platform.Adapter) []AgentStatus {
	results := make([]AgentStatus, 0, len(coreSources))
	for _, ag := range AllAdapters() {
		src := coreSource(p, ag)
		detected, loc := ag.Detect(p)
		registered := hasRegistration(src.cfgPath, src.format, src.mcpKey)
		results = append(results, buildAgentStatus(src.platformID, src.platformName, src.platformIcon, src.platformMono, true, detected || registered, registered, loc, src.cfgPath))
	}
	return results
}

// DetectAllWithCustom scans built-in, custom/adopted, and known third-party coding harnesses read-only.
func DetectAllWithCustom(p platform.Adapter, custom []registry.CustomAgentConfig) []AgentStatus {
	results := DetectCore(p)
	customIDs := make(map[string]bool, len(custom))
	for _, c := range custom {
		valid, err := ValidateCustomAgent(c)
		if err != nil || customIDs[valid.ID] {
			continue
		}
		customIDs[valid.ID] = true
		adapter := &CustomAdapter{Cfg: valid}
		detected, loc := adapter.Detect(p)
		cfgPath, _ := adapter.ConfigPath(p)
		registered := hasRegistration(cfgPath, valid.Format, valid.MCPKey)
		if registered {
			detected = true
		}
		icon := valid.Icon
		mono := valid.Mono
		if icon == "" {
			icon = "/icons/mcp.svg"
			mono = true
		}
		st := buildAgentStatus(valid.ID, valid.Name, icon, mono, true, detected, registered, loc, cfgPath)
		st.Custom = true
		st.Format = valid.Format
		st.MCPKey = valid.MCPKey
		st.Binary = valid.Binary
		st.SkillsDir = valid.SkillsDir
		results = append(results, st)
	}

	home, _ := p.HomeDir()
	catalog := platform.ScanAgentCLIs(p)
	byID := make(map[string]platform.AgentCLI, len(catalog))
	for _, cli := range catalog {
		byID[cli.ID] = cli
	}
	for _, probe := range extraHarnessProbes {
		cli := byID[probe.id]
		delete(byID, probe.id)
		if customIDs[probe.id] {
			continue
		}
		bin, loc := probe.binary(p, cli)
		detected := loc != ""

		// 2. Check installed desktop app bundles.
		if !detected {
			for _, app := range probe.apps {
				if appPath, ok := p.AppInstalled(app); ok {
					detected = true
					loc = appPath
					break
				}
			}
		}

		// 3. Check MCP config file paths and whether amb is already registered.
		var cfgPath string
		var relCfgUsed string
		var registered bool
		if home != "" && len(probe.cfgPaths) > 0 {
			relCfgUsed = probe.cfgPaths[0]
			cfgPath = filepath.Join(home, relCfgUsed)
			for _, rel := range probe.cfgPaths {
				cand := filepath.Join(home, rel)
				if _, err := os.Stat(cand); err == nil {
					detected = true
					relCfgUsed = rel
					cfgPath = cand
					if loc == "" {
						loc = cand
					}
					format := inferFormatFromPath(rel)
					registered = hasRegistration(cand, format, mcpSectionKeys...)
					break
				}
			}
		}

		// 4. Check known harness data/config directories.
		if !detected && home != "" {
			for _, relDir := range probe.detectDirs {
				candDir := filepath.Join(home, relDir)
				if _, err := os.Stat(candDir); err == nil {
					detected = true
					loc = candDir
					break
				}
			}
		}

		st := buildAgentStatus(probe.id, probe.name, probe.icon, probe.mono, false, detected, registered, loc, cfgPath)
		if len(probe.cfgPaths) > 0 {
			st.Adoptable = true
			st.Format = inferFormatFromPath(relCfgUsed)
			st.MCPKey = inferMCPKeyForProbe(probe.id, relCfgUsed, st.Format)
			st.SkillsDir = inferSkillsDirForProbe(probe.id)
		}
		st.Binary = bin
		results = append(results, st)
	}

	// CLIs without a known configuration schema are discovery-only.
	for _, cli := range catalog {
		if _, ok := byID[cli.ID]; !ok || customIDs[cli.ID] {
			continue
		}
		if _, core := coreSources[cli.ID]; core {
			continue
		}
		st := buildAgentStatus(cli.ID, cli.Name, cli.Icon, cli.Mono, false, cli.Path != "", false, cli.Path, "")
		st.Binary = cli.Command
		results = append(results, st)
	}
	sort.SliceStable(results, func(i, j int) bool {
		return statusRank(results[i].Status) < statusRank(results[j].Status)
	})
	return results
}

func buildAgentStatus(id, name, icon string, mono, installable, detected, registered bool, loc, cfgPath string) AgentStatus {
	status := "not detected"
	desc := "not installed on this machine"
	if cfgPath != "" {
		desc = fmt.Sprintf("not installed on this machine (%s)", cfgPath)
	}
	switch {
	case registered:
		status = "registered"
		if loc != "" && cfgPath != "" {
			desc = fmt.Sprintf("detected (%s) and amb registered in %s", loc, cfgPath)
		} else if cfgPath != "" {
			desc = fmt.Sprintf("amb registered in %s", cfgPath)
		} else {
			desc = "amb registered"
		}
	case detected:
		status = "detected"
		if loc != "" {
			desc = fmt.Sprintf("detected (%s) — not registered yet", loc)
		} else {
			desc = "detected — not registered yet"
		}
	}
	return AgentStatus{
		ID:          id,
		Name:        name,
		Icon:        icon,
		Mono:        mono,
		Detected:    detected,
		Registered:  registered,
		Installable: installable,
		Status:      status,
		Location:    loc,
		ConfigPath:  cfgPath,
		Desc:        desc,
	}
}

// Only an MCP entry named amb counts. Paths, comments and sibling settings
// can contain the same letters without registering the server.
func hasRegistration(path, format string, keys ...string) bool {
	root, ok := readPlatformConfigRoot(path, format)
	if !ok {
		return false
	}
	for _, key := range keys {
		servers, ok := mcpSection(root, format, key)
		if !ok {
			continue
		}
		entry, ok := toStringAnyMap(servers["amb"])
		if !ok {
			continue
		}
		if _, _, valid := parseMCPEntry("amb", entry, false); valid {
			return true
		}
	}
	return false
}

func statusRank(s string) int {
	switch s {
	case "registered":
		return 0
	case "detected":
		return 1
	default:
		return 2
	}
}
