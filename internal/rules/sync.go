package rules

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/platform"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/registry"
)

const (
	StartMarker = "<!-- amb:rules:start -->"
	EndMarker   = "<!-- amb:rules:end -->"
)

// SyncResult describes the effect of syncing rules to one agent target.
type SyncResult struct {
	Agent   string `json:"agent"`
	Path    string `json:"path"`
	Action  string `json:"action"` // "created", "updated", "unchanged", "removed", "dry-run"
	Message string `json:"message,omitempty"`
}

// Sync copies the shared preferences into each target agent's rules file
// inside managed markers, preserving all user-authored content outside the markers.
// Symlinks are intentionally never used so Windows works reliably without admin rights.
func Sync(adapter platform.Adapter, cfg registry.RulesConfig, dryRun bool) ([]SyncResult, error) {
	targets := cfg.Targets
	if len(targets) == 0 {
		targets = []string{"claude", "codex", "gemini", "opencode", "hermes"}
	}
	block := buildManagedBlock(cfg.Preferences)
	results := make([]SyncResult, 0, len(targets))

	for _, agent := range targets {
		targetPath, err := targetRulesPath(adapter, agent)
		if err != nil {
			return results, err
		}
		res, err := mergeRulesFile(targetPath, agent, block, dryRun)
		if err != nil {
			return results, err
		}
		results = append(results, res)
	}
	return results, nil
}

// Remove strips only the amb managed block from each target agent's rules file.
func Remove(adapter platform.Adapter, targets []string, dryRun bool) ([]SyncResult, error) {
	if len(targets) == 0 {
		targets = []string{"claude", "codex", "gemini", "opencode", "hermes"}
	}
	results := make([]SyncResult, 0, len(targets))
	for _, agent := range targets {
		targetPath, err := targetRulesPath(adapter, agent)
		if err != nil {
			return results, err
		}
		existing, err := os.ReadFile(targetPath)
		if err != nil {
			if os.IsNotExist(err) {
				results = append(results, SyncResult{Agent: agent, Path: targetPath, Action: "unchanged"})
				continue
			}
			return results, err
		}
		updated, changed := stripManagedBlock(string(existing))
		if !changed {
			results = append(results, SyncResult{Agent: agent, Path: targetPath, Action: "unchanged"})
			continue
		}
		if dryRun {
			results = append(results, SyncResult{Agent: agent, Path: targetPath, Action: "dry-run", Message: "would remove amb rules block"})
			continue
		}
		if err := os.WriteFile(targetPath, []byte(updated), 0o644); err != nil {
			return results, err
		}
		results = append(results, SyncResult{Agent: agent, Path: targetPath, Action: "removed"})
	}
	return results, nil
}

func targetRulesPath(adapter platform.Adapter, agent string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(agent)) {
	case "claude", "claude-code":
		return adapter.ClaudeRulesPath()
	case "codex", "codex-cli":
		return adapter.CodexRulesPath()
	case "gemini", "gemini-cli":
		return adapter.GeminiRulesPath()
	case "opencode", "open-code":
		return adapter.OpenCodeRulesPath()
	case "hermes", "hermesagent", "hermes-agent":
		return adapter.HermesRulesPath()
	default:
		return "", fmt.Errorf("unknown rules target agent %q", agent)
	}
}

func buildManagedBlock(prefs string) string {
	trimmed := strings.TrimSpace(prefs)
	return fmt.Sprintf("%s\n## Shared Preferences (managed by amb)\n\n%s\n%s", StartMarker, trimmed, EndMarker)
}

func mergeRulesFile(path, agent, block string, dryRun bool) (SyncResult, error) {
	existingBytes, err := os.ReadFile(path)
	existed := true
	if err != nil {
		if os.IsNotExist(err) {
			existed = false
		} else {
			return SyncResult{}, err
		}
	}

	existing := string(existingBytes)
	next := upsertManagedBlock(existing, block)
	if existed && next == existing {
		return SyncResult{Agent: agent, Path: path, Action: "unchanged"}, nil
	}

	if dryRun {
		action := "would update"
		if !existed {
			action = "would create"
		}
		return SyncResult{Agent: agent, Path: path, Action: "dry-run", Message: action}, nil
	}

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return SyncResult{}, err
	}
	if err := os.WriteFile(path, []byte(next), 0o644); err != nil {
		return SyncResult{}, err
	}
	action := "updated"
	if !existed {
		action = "created"
	}
	return SyncResult{Agent: agent, Path: path, Action: action}, nil
}

func upsertManagedBlock(content, block string) string {
	startIdx := strings.Index(content, StartMarker)
	endIdx := strings.Index(content, EndMarker)
	if startIdx != -1 && endIdx != -1 && endIdx > startIdx {
		before := content[:startIdx]
		after := content[endIdx+len(EndMarker):]
		return before + block + after
	}
	if strings.TrimSpace(content) == "" {
		return block + "\n"
	}
	sep := "\n\n"
	if strings.HasSuffix(content, "\n\n") {
		sep = ""
	} else if strings.HasSuffix(content, "\n") {
		sep = "\n"
	}
	return content + sep + block + "\n"
}

func stripManagedBlock(content string) (string, bool) {
	startIdx := strings.Index(content, StartMarker)
	endIdx := strings.Index(content, EndMarker)
	if startIdx == -1 || endIdx == -1 || endIdx <= startIdx {
		return content, false
	}
	before := strings.TrimRight(content[:startIdx], "\n")
	after := strings.TrimLeft(content[endIdx+len(EndMarker):], "\n")
	if before == "" && after == "" {
		return "", true
	}
	if before == "" {
		return after + "\n", true
	}
	if after == "" {
		return before + "\n", true
	}
	return before + "\n\n" + after + "\n", true
}
