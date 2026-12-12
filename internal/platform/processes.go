package platform

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// RunningAgent describes an active local AI CLI or desktop application process.
type RunningAgent struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Icon    string `json:"icon,omitempty"`
	Mono    bool   `json:"mono,omitempty"`
	Kind    string `json:"kind"` // "cli" or "app"
	PID     int    `json:"pid"`
	Command string `json:"command"`
	CWD     string `json:"cwd,omitempty"`
	Folder  string `json:"folder,omitempty"`
	ViaAMB  bool   `json:"via_amb,omitempty"`
}

type rawProcess struct {
	PID     int
	PPID    int
	Command string
	CWD     string
}

type desktopAppRule struct {
	id        string
	name      string
	icon      string
	mono      bool
	macBundle string
	winBinary string
}

var desktopAppRules = []desktopAppRule{
	{id: "claude", name: "Claude Desktop", icon: "/icons/claude.svg", macBundle: "claude.app/contents/macos/claude", winBinary: "claude.exe"},
	{id: "cursor", name: "Cursor", icon: "/icons/cursor.svg", mono: true, macBundle: "cursor.app/contents/macos/cursor", winBinary: "cursor.exe"},
	{id: "windsurf", name: "Windsurf", icon: "/icons/windsurf.svg", mono: true, macBundle: "windsurf.app/contents/macos/windsurf", winBinary: "windsurf.exe"},
	{id: "antigravity", name: "Antigravity", icon: "/icons/antigravity.svg", macBundle: "antigravity.app/contents/macos/antigravity", winBinary: "antigravity.exe"},
	{id: "kiro", name: "Kiro", icon: "/icons/kiro.svg", macBundle: "kiro.app/contents/macos/kiro", winBinary: "kiro.exe"},
	{id: "trae", name: "Trae", icon: "/icons/trae.svg", macBundle: "trae.app/contents/macos/trae", winBinary: "trae.exe"},
	{id: "zed", name: "Zed", icon: "/icons/zed.svg", macBundle: "zed.app/contents/macos/zed", winBinary: "zed.exe"},
	{id: "lmstudio", name: "LM Studio", icon: "/icons/lmstudio.svg", mono: true, macBundle: "lm studio.app/contents/macos/lm studio", winBinary: "lm studio.exe"},
}

var scriptRunners = map[string]bool{
	"node": true, "bun": true, "deno": true, "tsx": true,
	"python": true, "python3": true, "uv": true, "uvx": true,
	"npx": true, "pnpx": true, "bunx": true,
}

var secretFlagNames = map[string]bool{
	"--api-key": true, "--apikey": true, "--token": true, "--secret": true,
	"--password": true, "--auth": true, "--header": true, "-h": true,
}

// ListRunningAgents inspects local OS processes and returns running AI CLIs and desktop apps.
func (a *defaultAdapter) ListRunningAgents(ctx context.Context) ([]RunningAgent, error) {
	procs, err := listRawProcesses(ctx)
	if err != nil {
		return []RunningAgent{}, err
	}
	homeDir, _ := a.HomeDir()
	matched := matchRunningAgents(procs, os.Getpid(), homeDir)
	if len(matched) == 0 {
		return []RunningAgent{}, nil
	}

	pids := make([]int, len(matched))
	for i, item := range matched {
		pids[i] = item.PID
	}
	cwds := resolveProcessCWDs(ctx, pids)
	for i := range matched {
		cwd := matched[i].CWD
		if resolved := strings.TrimSpace(cwds[matched[i].PID]); resolved != "" {
			cwd = resolved
		}
		matched[i].CWD = cwd
		matched[i].Folder = formatShortFolder(cwd, homeDir)
	}
	return matched, nil
}

// parseUnixPSOutput parses output of `ps -axo pid=,ppid=,command=` (or args=).
func parseUnixPSOutput(out string) []rawProcess {
	lines := strings.Split(out, "\n")
	procs := make([]rawProcess, 0, len(lines))
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 3 {
			continue
		}
		pid, err := strconv.Atoi(fields[0])
		if err != nil || pid <= 0 {
			continue
		}
		ppid, err := strconv.Atoi(fields[1])
		if err != nil || ppid < 0 {
			continue
		}
		// Preserve spacing in command remainder for macOS .app paths and flag quoting.
		rest := strings.TrimSpace(strings.TrimPrefix(line, fields[0]))
		rest = strings.TrimSpace(strings.TrimPrefix(rest, fields[1]))
		if rest == "" {
			continue
		}
		procs = append(procs, rawProcess{PID: pid, PPID: ppid, Command: rest})
	}
	return procs
}

// parseLsofCwdOutput parses output of `lsof -a -d cwd -Fn -p ...`.
func parseLsofCwdOutput(out string) map[int]string {
	cwds := make(map[int]string)
	currentPID := 0
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimRight(line, "\r")
		if len(line) < 2 {
			continue
		}
		switch line[0] {
		case 'p':
			if pid, err := strconv.Atoi(strings.TrimSpace(line[1:])); err == nil && pid > 0 {
				currentPID = pid
			} else {
				currentPID = 0
			}
		case 'n':
			if currentPID > 0 {
				path := strings.TrimSpace(line[1:])
				if path != "" {
					cwds[currentPID] = path
				}
			}
		}
	}
	return cwds
}

func tokenizeCommand(cmd string) []string {
	cmd = strings.TrimSpace(cmd)
	if cmd == "" {
		return nil
	}

	// macOS `ps -axo command=` prints unquoted `.app/Contents/MacOS/App Name` executables.
	if !strings.HasPrefix(cmd, `"`) && !strings.HasPrefix(cmd, `'`) {
		lower := strings.ToLower(cmd)
		if marker := strings.Index(lower, ".app/contents/macos/"); marker >= 0 {
			afterMarker := marker + len(".app/contents/macos/")
			splitAt := len(cmd)
			for i := afterMarker; i < len(cmd); i++ {
				if cmd[i] == ' ' && i+1 < len(cmd) && (cmd[i+1] == '-' || cmd[i+1] == '/') {
					splitAt = i
					break
				}
			}
			head := strings.TrimSpace(cmd[:splitAt])
			tail := strings.TrimSpace(cmd[splitAt:])
			tokens := []string{head}
			if tail != "" {
				tokens = append(tokens, splitQuotedArgs(tail)...)
			}
			return tokens
		}
	}

	return splitQuotedArgs(cmd)
}

func splitQuotedArgs(s string) []string {
	var tokens []string
	var cur strings.Builder
	var quote byte
	inToken := false

	for i := 0; i < len(s); i++ {
		ch := s[i]
		if quote != 0 {
			if ch == quote {
				quote = 0
			} else if ch == '\\' && quote == '"' && i+1 < len(s) {
				i++
				cur.WriteByte(s[i])
			} else {
				cur.WriteByte(ch)
			}
			inToken = true
			continue
		}
		switch ch {
		case '"', '\'':
			quote = ch
			inToken = true
		case ' ', '\t', '\r', '\n':
			if inToken {
				tokens = append(tokens, cur.String())
				cur.Reset()
				inToken = false
			}
		default:
			cur.WriteByte(ch)
			inToken = true
		}
	}
	if inToken {
		tokens = append(tokens, cur.String())
	}
	return tokens
}

func normalizeBinName(arg string) string {
	s := strings.TrimSpace(arg)
	if s == "" {
		return ""
	}
	s = strings.ReplaceAll(s, `\`, "/")
	base := strings.ToLower(filepath.Base(s))
	base = strings.TrimSuffix(base, ".exe")
	base = strings.TrimSuffix(base, ".cmd")
	base = strings.TrimSuffix(base, ".bat")
	return base
}

func isNoiseProcess(raw string, args []string) bool {
	if len(args) == 0 {
		return true
	}
	lowerRaw := strings.ToLower(raw)
	for _, needle := range []string{
		".app/contents/frameworks/",
		" helper",
		"--type=renderer",
		"--type=gpu-process",
		"--type=utility",
		"--type=zygote",
		"--type=crashpad",
		"crashpad",
		"shipit",
		"language_server",
		"chrome-native-host",
	} {
		if strings.Contains(lowerRaw, needle) {
			return true
		}
	}
	bin := normalizeBinName(args[0])
	if bin == "amb" || bin == "amb-desktop" || bin == "agent hub" {
		return true
	}
	return false
}

func isAMBServeProcess(args []string) bool {
	if len(args) < 2 || normalizeBinName(args[0]) != "amb" {
		return false
	}
	for _, arg := range args[1:] {
		if arg == "serve" {
			return true
		}
	}
	return false
}

func matchProcessSpec(raw string, args []string) (id, name, icon string, mono bool, kind string, runnerShift int, ok bool) {
	if isNoiseProcess(raw, args) {
		return "", "", "", false, "", 0, false
	}

	headLower := strings.ToLower(strings.ReplaceAll(args[0], `\`, "/"))
	for _, app := range desktopAppRules {
		if strings.Contains(headLower, app.macBundle) {
			return app.id, app.name, app.icon, app.mono, "app", 0, true
		}
		if app.winBinary != "" && (strings.HasSuffix(headLower, "/"+app.winBinary) || headLower == app.winBinary) {
			// Avoid misclassifying standalone claude.exe CLI binaries on Windows as Claude Desktop.
			if app.id == "claude" && !strings.Contains(headLower, "anthropicclaude") && !strings.Contains(headLower, "/claude/claude.exe") {
				continue
			}
			return app.id, app.name, app.icon, app.mono, "app", 0, true
		}
	}

	bin := normalizeBinName(args[0])
	if bin == "agent" && cursorLauncher(args[0]) {
		bin = "cursor-agent"
	}
	for _, rule := range cliAgentRules {
		for _, targetBin := range rule.binaries {
			if bin == targetBin && matchesSubcommand(rule.requireSub, args[1:]) {
				return rule.id, rule.name, rule.icon, rule.mono, "cli", 0, true
			}
		}
	}

	if scriptRunners[bin] && len(args) > 1 {
		targetIdx, targetVal := extractRunnerTarget(bin, args[1:])
		if targetIdx > 0 && targetVal != "" {
			normTarget := strings.ToLower(strings.ReplaceAll(targetVal, `\`, "/"))
			targetBase := normalizeScriptTarget(normTarget)
			for _, rule := range cliAgentRules {
				if len(rule.requireSub) > 0 {
					continue
				}
				// Short names like pi.py need a package hint, not just a matching basename.
				for _, targetBin := range rule.binaries {
					if targetBase == targetBin && len(targetBin) > 2 {
						return rule.id, rule.name, rule.icon, rule.mono, "cli", targetIdx, true
					}
				}
				for _, hint := range rule.scriptHints {
					if matchesScriptHint(normTarget, hint) {
						return rule.id, rule.name, rule.icon, rule.mono, "cli", targetIdx, true
					}
				}
			}
		}
	}

	return "", "", "", false, "", 0, false
}

func matchesScriptHint(target, hint string) bool {
	// A scoped npm package may have a version suffix or a nested entrypoint.
	if strings.HasPrefix(hint, "@") && !strings.HasSuffix(hint, "/") {
		_, after, ok := strings.Cut("/"+target, "/"+hint)
		return ok && (after == "" || after[0] == '/' || after[0] == '@')
	}
	return strings.Contains(target, hint)
}

func matchesSubcommand(required, rest []string) bool {
	if len(required) == 0 {
		return true
	}
	for _, arg := range rest {
		if strings.HasPrefix(arg, "-") {
			continue
		}
		for _, want := range required {
			if strings.EqualFold(arg, want) {
				return true
			}
		}
		return false
	}
	return false
}

func extractRunnerTarget(runner string, rest []string) (int, string) {
	for i := 0; i < len(rest); i++ {
		arg := rest[i]
		offset := i + 1
		if (runner == "python" || runner == "python3") && arg == "-m" && i+1 < len(rest) {
			return offset + 1, rest[i+1]
		}
		if runner == "uv" && (arg == "run" || arg == "tool") {
			continue
		}
		if strings.HasPrefix(arg, "-") {
			continue
		}
		return offset, arg
	}
	return 0, ""
}

func normalizeScriptTarget(normTarget string) string {
	base := normalizeBinName(normTarget)
	for _, ext := range []string{".js", ".mjs", ".cjs", ".ts", ".py"} {
		base = strings.TrimSuffix(base, ext)
	}
	if at := strings.LastIndex(base, "@"); at > 0 {
		base = base[:at]
	}
	return base
}

func matchRunningAgents(procs []rawProcess, selfPID int, homeDir string) []RunningAgent {
	byPID := make(map[int]rawProcess, len(procs))
	ambServePIDs := make([]rawProcess, 0)
	for _, p := range procs {
		byPID[p.PID] = p
		args := tokenizeCommand(p.Command)
		if isAMBServeProcess(args) {
			ambServePIDs = append(ambServePIDs, p)
		}
	}

	type matchedEntry struct {
		agent RunningAgent
		ppid  int
	}
	entries := make([]matchedEntry, 0)
	byMatchedPID := make(map[int]int)

	for _, p := range procs {
		if p.PID <= 0 || p.PID == selfPID {
			continue
		}
		args := tokenizeCommand(p.Command)
		id, name, icon, mono, kind, runnerShift, ok := matchProcessSpec(p.Command, args)
		if !ok {
			continue
		}
		displayCmd := formatRunningCommand(id, name, kind, args, runnerShift)
		agent := RunningAgent{
			ID:      id,
			Name:    name,
			Icon:    icon,
			Mono:    mono,
			Kind:    kind,
			PID:     p.PID,
			Command: displayCmd,
			CWD:     strings.TrimSpace(p.CWD),
			Folder:  formatShortFolder(p.CWD, homeDir),
		}
		byMatchedPID[p.PID] = len(entries)
		entries = append(entries, matchedEntry{agent: agent, ppid: p.PPID})
	}

	// Mark agents that host an `amb serve` MCP server process as `via_amb`.
	for _, ambProc := range ambServePIDs {
		curPID := ambProc.PPID
		for depth := 0; depth < 6 && curPID > 1; depth++ {
			if idx, ok := byMatchedPID[curPID]; ok {
				entries[idx].agent.ViaAMB = true
			}
			parent, ok := byPID[curPID]
			if !ok || parent.PPID == curPID {
				break
			}
			curPID = parent.PPID
		}
	}

	// Parent-child dedup for same agent ID (e.g., `npx codex` -> `node .../codex.js`).
	dropParent := make(map[int]bool)
	for _, e := range entries {
		if parentIdx, ok := byMatchedPID[e.ppid]; ok && entries[parentIdx].agent.ID == e.agent.ID {
			dropParent[entries[parentIdx].agent.PID] = true
		}
	}

	out := make([]RunningAgent, 0, len(entries))
	for i := range entries {
		if dropParent[entries[i].agent.PID] {
			continue
		}
		// Preserve parent's ViaAMB flag if parent wrapper was deduped.
		if parentIdx, ok := byMatchedPID[entries[i].ppid]; ok && dropParent[entries[parentIdx].agent.PID] && entries[parentIdx].agent.ViaAMB {
			entries[i].agent.ViaAMB = true
		}
		out = append(out, entries[i].agent)
	}

	sort.Slice(out, func(i, j int) bool {
		if out[i].Kind != out[j].Kind {
			return out[i].Kind == "cli"
		}
		if out[i].ViaAMB != out[j].ViaAMB {
			return out[i].ViaAMB
		}
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].PID < out[j].PID
	})
	return out
}

func formatRunningCommand(id, name, kind string, args []string, runnerShift int) string {
	if len(args) == 0 {
		return id
	}
	if kind == "app" {
		return name
	}

	parts := make([]string, 0, len(args))
	if runnerShift > 0 && runnerShift < len(args) {
		head := id
		if head == "" {
			head = normalizeScriptTarget(strings.ToLower(strings.ReplaceAll(args[runnerShift], `\`, "/")))
		}
		parts = append(parts, head)
		parts = append(parts, sanitizeCommandArgs(args[runnerShift+1:])...)
	} else {
		parts = append(parts, normalizeBinName(args[0]))
		parts = append(parts, sanitizeCommandArgs(args[1:])...)
	}

	joined := strings.Join(parts, " ")
	runes := []rune(joined)
	if len(runes) > 64 {
		return string(runes[:63]) + "…"
	}
	return joined
}

func sanitizeCommandArgs(args []string) []string {
	out := make([]string, 0, len(args))
	redactNext := false
	for _, arg := range args {
		if redactNext {
			out = append(out, "***")
			redactNext = false
			continue
		}
		lower := strings.ToLower(arg)
		if secretFlagNames[lower] {
			out = append(out, arg)
			redactNext = true
			continue
		}
		if eq := strings.IndexByte(arg, '='); eq > 0 {
			key := strings.ToLower(arg[:eq])
			val := arg[eq+1:]
			if secretFlagNames[key] || strings.Contains(key, "key") || strings.Contains(key, "token") || strings.Contains(key, "secret") || strings.Contains(key, "password") || looksLikeSecretToken(val) {
				out = append(out, arg[:eq+1]+"***")
				continue
			}
		}
		if looksLikeSecretToken(arg) {
			out = append(out, "***")
			continue
		}
		out = append(out, arg)
	}
	return out
}

func looksLikeSecretToken(val string) bool {
	if val == "" {
		return false
	}
	lower := strings.ToLower(val)
	return strings.HasPrefix(lower, "sk-") ||
		strings.HasPrefix(lower, "ghp_") ||
		strings.HasPrefix(lower, "xox") ||
		strings.HasPrefix(lower, "bearer ")
}

func formatShortFolder(cwd, homeDir string) string {
	cwd = strings.TrimSpace(cwd)
	if cwd == "" {
		return ""
	}
	clean := filepath.Clean(cwd)
	if homeDir != "" && clean == filepath.Clean(homeDir) {
		return "~"
	}
	if clean == "/" || clean == `\` {
		return clean
	}
	return filepath.Base(clean)
}
