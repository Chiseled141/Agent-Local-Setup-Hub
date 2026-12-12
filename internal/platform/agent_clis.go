package platform

import (
	"os/exec"
	"path/filepath"
	"strings"
)

// AgentCLI is a local executable candidate. Discovery never starts the command.
type AgentCLI struct {
	HelpTopics []string `json:"help_topics" yaml:"help_topics"`
	ID         string   `json:"id" yaml:"id"`
	Name       string   `json:"name" yaml:"name"`
	Command    string   `json:"command" yaml:"command"`
	Path       string   `json:"path" yaml:"path"`
	Icon       string   `json:"icon,omitempty" yaml:"icon,omitempty"`
	Mono       bool     `json:"mono,omitempty" yaml:"mono,omitempty"`
}

type cliAgentRule struct {
	id          string
	name        string
	icon        string
	mono        bool
	binaries    []string
	scriptHints []string
	requireSub  []string
}

var cliAgentRules = []cliAgentRule{
	{id: "qoder", name: "Qoder CLI", icon: "/icons/qoder.svg", binaries: []string{"qodercli"}},
	{id: "antigravity", name: "Antigravity CLI", icon: "/icons/antigravity.svg", binaries: []string{"agy"}},
	{id: "claude", name: "Claude Code", icon: "/icons/claude.svg", binaries: []string{"claude"}, scriptHints: []string{"@anthropic-ai/claude-code", "claude-code", "/claude"}},
	{id: "codex", name: "Codex CLI", icon: "/icons/codex.svg", binaries: []string{"codex"}, scriptHints: []string{"@openai/codex", "/codex"}},
	{id: "gemini", name: "Gemini CLI", icon: "/icons/gemini.svg", binaries: []string{"gemini"}, scriptHints: []string{"@google/gemini-cli", "gemini-cli", "/gemini"}},
	{id: "opencode", name: "OpenCode", icon: "/icons/opencode.svg", mono: true, binaries: []string{"opencode"}, scriptHints: []string{"/opencode"}},
	{id: "hermes", name: "Hermes Agent", icon: "/icons/hermesagent.svg", mono: true, binaries: []string{"hermes"}, scriptHints: []string{"hermes_cli", "hermes-agent", "/hermes"}},
	{id: "dsh", name: "DeepSeek Harness", icon: "/icons/deepseek.svg", binaries: []string{"dsh", "deepseek-harness"}, scriptHints: []string{"deepseek-harness", "/dsh"}},
	{id: "qwen", name: "Qwen Code", icon: "/icons/qwen.svg", binaries: []string{"qwen"}, scriptHints: []string{"@qwen-code/qwen-code", "qwen-code", "/qwen"}},
	{id: "kimi", name: "Kimi CLI", icon: "/icons/kimi.svg", binaries: []string{"kimi"}, scriptHints: []string{"kimi-cli", "/kimi"}},
	{id: "amp", name: "Amp", icon: "/icons/amp.svg", binaries: []string{"amp"}, scriptHints: []string{"@sourcegraph/amp", "/amp"}},
	{id: "goose", name: "Goose", icon: "/icons/goose.svg", mono: true, binaries: []string{"goose"}, scriptHints: []string{"/goose"}},
	{id: "aider", name: "Aider", icon: "/icons/mcp.svg", mono: true, binaries: []string{"aider"}, scriptHints: []string{"aider_chat", "aider-chat", "/aider"}},
	{id: "kilocode", name: "Kilo Code", icon: "/icons/kilocode.svg", mono: true, binaries: []string{"kilo", "kilocode"}, scriptHints: []string{"@kilocode/", "/kilocode"}},
	{id: "openclaw", name: "OpenClaw", icon: "/icons/openclaw.svg", binaries: []string{"openclaw"}, scriptHints: []string{"openclaw", "/openclaw"}},
	{id: "openhands", name: "OpenHands", icon: "/icons/openhands.svg", binaries: []string{"openhands"}, scriptHints: []string{"openhands", "/openhands"}},
	{id: "githubcopilot", name: "GitHub Copilot CLI", icon: "/icons/githubcopilot.svg", mono: true, binaries: []string{"copilot"}, scriptHints: []string{"@github/copilot"}},
	{id: "kiro", name: "Kiro CLI", icon: "/icons/kiro.svg", binaries: []string{"kiro-cli"}},
	{id: "cursor", name: "Cursor Agent", icon: "/icons/cursor.svg", mono: true, binaries: []string{"cursor-agent"}},
	{id: "cline", name: "Cline CLI", icon: "/icons/cline.svg", mono: true, binaries: []string{"cline"}, scriptHints: []string{"node_modules/cline/"}},
	{id: "junie", name: "JetBrains Junie CLI", icon: "/icons/junie.svg", binaries: []string{"junie"}},
	{id: "mistral-vibe", name: "Mistral Vibe", icon: "/icons/mistral.svg", binaries: []string{"vibe"}, scriptHints: []string{"mistral-vibe"}},
	{id: "codebuddy", name: "CodeBuddy Code", icon: "/icons/codebuddy.svg", binaries: []string{"codebuddy"}},
	{id: "droid", name: "Factory Droid", icon: "/icons/mcp.svg", mono: true, binaries: []string{"droid"}},
	{id: "pi", name: "Pi Coding Agent", icon: "/icons/mcp.svg", mono: true, binaries: []string{"pi"}, scriptHints: []string{"pi-coding-agent"}},
	{id: "continue", name: "Continue CLI", icon: "/icons/mcp.svg", mono: true, binaries: []string{"cn"}, scriptHints: []string{"@continuedev/cli"}},
	{id: "crush", name: "Crush", icon: "/icons/mcp.svg", mono: true, binaries: []string{"crush"}, scriptHints: []string{"@charmland/crush"}},
	{id: "auggie", name: "Augment Auggie", icon: "/icons/mcp.svg", mono: true, binaries: []string{"auggie"}, scriptHints: []string{"@augmentcode/auggie"}},
	{id: "oz", name: "Warp Oz CLI", icon: "/icons/warp.svg", binaries: []string{"oz"}},
	{id: "ollama", name: "Ollama", icon: "/icons/ollama.svg", mono: true, binaries: []string{"ollama"}, requireSub: []string{"serve", "run"}},
}

// ScanAgentCLIs returns one entry per harness, with an empty path when absent. Desktop launchers
// and services such as Ollama are separate from coding agents.
func ScanAgentCLIs(p Adapter) []AgentCLI {
	var out []AgentCLI
	for _, rule := range cliAgentRules {
		if len(rule.requireSub) != 0 {
			continue
		}
		out = append(out, rule.scan(p))
	}
	return out
}

// LookupAgentCLI resolves a single installer preset without probing other CLIs.
func LookupAgentCLI(p Adapter, id string) AgentCLI {
	for _, rule := range cliAgentRules {
		if len(rule.requireSub) == 0 && rule.harnessID() == id {
			return rule.scan(p)
		}
	}
	return AgentCLI{}
}

func (rule cliAgentRule) harnessID() string {
	// Preserve established installer IDs and running-process IDs.
	switch rule.id {
	case "qwen":
		return "qwen-code"
	case "kimi":
		return "kimi-cli"
	}
	return rule.id
}

func (rule cliAgentRule) scan(p Adapter) AgentCLI {
	cmd, path := rule.lookup(p)
	id := rule.harnessID()
	return AgentCLI{
		ID: id, Name: rule.name, Command: cmd, Path: path, Icon: rule.icon, Mono: rule.mono,
		HelpTopics: append([]string{}, guideTopics[id]...),
	}
}

func (rule cliAgentRule) lookup(p Adapter) (string, string) {
	for _, cmd := range rule.binaries {
		if path, ok := p.LookPath(cmd); ok {
			return cmd, path
		}
	}
	if rule.id == "cursor" {
		if path, ok := p.LookPath("agent"); ok && cursorLauncher(path) {
			return "agent", path
		}
	}
	// Native installers can use private bin directories outside a GUI's PATH.
	// Never add those directories to the search path for unrelated commands.
	if rule.id == "amp" || rule.id == "opencode" {
		if home, err := p.HomeDir(); err == nil && filepath.IsAbs(home) {
			cmd := rule.binaries[0]
			if path, err := exec.LookPath(filepath.Join(home, "."+rule.id, "bin", cmd)); err == nil {
				return cmd, path
			}
		}
	}
	return rule.binaries[0], ""
}

// "agent" alone is too generic to identify Cursor.
func cursorLauncher(path string) bool {
	if !filepath.IsAbs(path) {
		return false
	}
	target, err := filepath.EvalSymlinks(path)
	if err != nil {
		return false
	}
	return normalizeBinName(target) == "cursor-agent" || strings.Contains(strings.ToLower(filepath.ToSlash(target)), "/cursor-agent/")
}
