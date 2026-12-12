package skills

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/platform"
)

const (
	scanMaxDepth       = 7
	scanMaxDirs        = 60000
	scanDefaultTimeout = 12 * time.Second
)

// ScanResponse extends ListResponse with computer-wide discovery metrics.
type ScanResponse struct {
	ListResponse
	ScannedDirs int  `json:"scanned_dirs"`
	FoundExtra  int  `json:"found_extra"`
	Truncated   bool `json:"truncated"`
}

type extraHarnessSkillRoot struct {
	id  string
	rel string
}

var extraHarnessSkillRoots = []extraHarnessSkillRoot{
	{id: "antigravity", rel: filepath.Join(".gemini", "antigravity", "skills")},
	{id: "antigravity", rel: filepath.Join(".gemini", "antigravity", "global_skills")},
	{id: "cursor", rel: filepath.Join(".cursor", "skills")},
	{id: "windsurf", rel: filepath.Join(".windsurf", "skills")},
	{id: "windsurf", rel: filepath.Join(".codeium", "windsurf", "skills")},
	{id: "kiro", rel: filepath.Join(".kiro", "skills")},
	{id: "copilot", rel: filepath.Join(".copilot", "skills")},
	{id: "dsh", rel: filepath.Join(".dsh", "skills")},
	{id: "dsh", rel: filepath.Join(".config", "dsh", "skills")},
	{id: "qwen", rel: filepath.Join(".qwen", "skills")},
	{id: "kimi", rel: filepath.Join(".kimi", "skills")},
	{id: "amp", rel: filepath.Join(".config", "amp", "skills")},
	{id: "goose", rel: filepath.Join(".config", "goose", "skills")},
	{id: "kilocode", rel: filepath.Join(".kilocode", "skills")},
	{id: "kilocode", rel: filepath.Join(".config", "kilo", "skills")},
	{id: "openclaw", rel: filepath.Join(".openclaw", "skills")},
	{id: "openhands", rel: filepath.Join(".openhands", "skills")},
	{id: "trae", rel: filepath.Join(".trae", "skills")},
	{id: "qoder", rel: filepath.Join(".qoder", "skills")},
	{id: "junie", rel: filepath.Join(".junie", "skills")},
	{id: "roo", rel: filepath.Join(".roo", "skills")},
	{id: "cline", rel: filepath.Join(".cline", "skills")},
}

func extraSkillRoots(home string) []extraHarnessSkillRoot {
	if home == "" {
		return nil
	}
	out := make([]extraHarnessSkillRoot, 0, len(extraHarnessSkillRoots))
	for _, r := range extraHarnessSkillRoots {
		out = append(out, extraHarnessSkillRoot{
			id:  r.id,
			rel: filepath.Join(home, r.rel),
		})
	}
	return out
}

var skipWalkDirNames = map[string]bool{
	"node_modules":      true,
	".git":              true,
	".hg":               true,
	".svn":              true,
	"vendor":            true,
	"target":            true,
	"dist":              true,
	"build":             true,
	".next":             true,
	".nuxt":             true,
	"__pycache__":       true,
	".venv":             true,
	"venv":              true,
	".tox":              true,
	".cache":            true,
	"Caches":            true,
	".npm":              true,
	".pnpm-store":       true,
	".yarn":             true,
	".cargo":            true,
	".rustup":           true,
	".gradle":           true,
	".m2":               true,
	".Trash":            true,
	"Trash":             true,
	"site-packages":     true,
	"Pods":              true,
	"DerivedData":       true,
	".terraform":        true,
	".idea":             true,
	".vscode-server":    true,
	".system_generated": true,
}

var skipHomeTopLevelDirs = map[string]bool{
	"Applications":                 true,
	"Movies":                       true,
	"Music":                        true,
	"Pictures":                     true,
	"Public":                       true,
	"Photos Library.photoslibrary": true,
}

var skipAppSupportDirs = map[string]bool{
	"Google":        true,
	"Chrome":        true,
	"Firefox":       true,
	"Slack":         true,
	"Discord":       true,
	"Spotify":       true,
	"Steam":         true,
	"Zoom":          true,
	"Notion":        true,
	"Obsidian":      true,
	"Arc":           true,
	"BraveSoftware": true,
	"Microsoft":     true,
	"Apple":         true,
	"Adobe":         true,
	"Figma":         true,
}

// ScanComputer walks the user's home directory safely (without following symlinks
// or touching macOS TCC-protected folders) to discover any SKILL.md bundles.
func ScanComputer(ctx context.Context, adapter platform.Adapter) (*ScanResponse, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, scanDefaultTimeout)
		defer cancel()
	}

	listed, err := List(adapter)
	if err != nil {
		return nil, err
	}

	merged := make(map[string]*SkillInfo, len(listed.Skills))
	seenPaths := make(map[string]bool, len(listed.Skills))
	for i := range listed.Skills {
		cp := listed.Skills[i]
		cp.Agents = append([]string(nil), cp.Agents...)
		merged[cp.Slug] = &cp
		if cp.SourcePath != "" {
			seenPaths[filepath.Clean(cp.SourcePath)] = true
		}
	}

	home, err := adapter.HomeDir()
	if err != nil || home == "" {
		return &ScanResponse{ListResponse: *listed}, nil
	}
	home = filepath.Clean(home)
	hubDir, _ := adapter.SkillsDir()
	if hubDir != "" {
		hubDir = filepath.Clean(hubDir)
	}

	extraRoots := extraSkillRoots(home)
	scannedDirs := 0
	foundExtra := 0
	truncated := false

	type walkItem struct {
		path  string
		depth int
	}
	stack := []walkItem{{path: home, depth: 0}}

	for len(stack) > 0 {
		if ctx.Err() != nil || scannedDirs >= scanMaxDirs {
			truncated = true
			break
		}

		item := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		cur := item.path
		scannedDirs++

		if cur != home && hasRegularSkillMD(cur) {
			cleanCur := filepath.Clean(cur)
			if (hubDir == "" || !isWithinDir(hubDir, cleanCur)) && !seenPaths[cleanCur] {
				seenPaths[cleanCur] = true
				skillFile := filepath.Join(cleanCur, "SKILL.md")
				if rawBytes, readErr := os.ReadFile(skillFile); readErr == nil {
					if files, filesErr := collectRegularFiles(cleanCur); filesErr == nil {
						raw := string(rawBytes)
						title, desc := parseSkillMarkdown(raw, filepath.Base(cleanCur))
						slug := normalizeDiscoveredSlug(filepath.Base(cleanCur))
						if slug == "" {
							slug = normalizeDiscoveredSlug(title)
						}
						if slug != "" && ValidateSlug(slug) == nil {
							sourceTag := classifySkillSource(home, listed.Targets, extraRoots, cleanCur)
							if curSkill, ok := merged[slug]; ok {
								curSkill.addSource(sourceTag, cleanCur)
							} else {
								if title == "" {
									title = slug
								}
								merged[slug] = &SkillInfo{
									Slug:        slug,
									Name:        title,
									Description: desc,
									Content:     raw,
									InHub:       false,
									Agents:      []string{sourceTag},
									SourcePaths: map[string]string{sourceTag: cleanCur},
									SourcePath:  cleanCur,
									FileCount:   len(files),
								}
								foundExtra++
							}
						}
					}
				}
			}
			// Do not descend inside a skill folder once SKILL.md is found.
			continue
		}

		if item.depth >= scanMaxDepth {
			continue
		}

		entries, readErr := os.ReadDir(cur)
		if readErr != nil {
			continue
		}
		for i := len(entries) - 1; i >= 0; i-- {
			entry := entries[i]
			if entry.Type()&os.ModeSymlink != 0 || !entry.IsDir() {
				continue
			}
			name := entry.Name()
			nextPath := filepath.Join(cur, name)
			if shouldSkipWalkDir(home, hubDir, nextPath, name, item.depth+1) {
				continue
			}
			stack = append(stack, walkItem{path: nextPath, depth: item.depth + 1})
		}
	}

	out := make([]SkillInfo, 0, len(merged))
	for _, info := range merged {
		if info.Agents == nil {
			info.Agents = []string{}
		}
		out = append(out, *info)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].InHub != out[j].InHub {
			return out[i].InHub
		}
		return out[i].Slug < out[j].Slug
	})

	return &ScanResponse{
		ListResponse: ListResponse{
			HubDir:  listed.HubDir,
			Targets: listed.Targets,
			Skills:  out,
		},
		ScannedDirs: scannedDirs,
		FoundExtra:  foundExtra,
		Truncated:   truncated,
	}, nil
}

// ImportFromPath copy-imports a skill directory (or SKILL.md file) from any safe location inside
// the user's home or amb config directory into the hub.
func ImportFromPath(adapter platform.Adapter, srcDir, slug string) (*SkillInfo, error) {
	srcDir = strings.TrimSpace(srcDir)
	if srcDir == "" {
		return nil, fmt.Errorf("source_path is required")
	}
	home, _ := adapter.HomeDir()
	cfgDir, _ := adapter.ConfigDir()
	if srcDir == "~" || strings.HasPrefix(srcDir, "~/") || strings.HasPrefix(srcDir, `~\`) {
		if home == "" {
			return nil, fmt.Errorf("cannot expand ~ without home directory")
		}
		if srcDir == "~" {
			srcDir = home
		} else {
			srcDir = filepath.Join(home, filepath.FromSlash(srcDir[2:]))
		}
	}
	cleanSrc := filepath.Clean(srcDir)
	if !filepath.IsAbs(cleanSrc) {
		return nil, fmt.Errorf("source_path must be an absolute path")
	}
	if info, err := os.Lstat(cleanSrc); err == nil && info.Mode()&os.ModeSymlink == 0 && info.Mode().IsRegular() && strings.EqualFold(filepath.Base(cleanSrc), "SKILL.md") {
		cleanSrc = filepath.Dir(cleanSrc)
	}

	allowed := (home != "" && isWithinDir(filepath.Clean(home), cleanSrc)) ||
		(cfgDir != "" && isWithinDir(filepath.Clean(cfgDir), cleanSrc))
	if !allowed {
		return nil, fmt.Errorf("refusing to import skill outside home or config directory: %s", cleanSrc)
	}
	if err := ensureNotSymlinkDir(cleanSrc); err != nil {
		return nil, err
	}
	if !hasRegularSkillMD(cleanSrc) {
		return nil, fmt.Errorf("no SKILL.md found in %s", cleanSrc)
	}

	slug = strings.TrimSpace(slug)
	if slug == "" {
		slug = normalizeDiscoveredSlug(filepath.Base(cleanSrc))
	}
	if err := ValidateSlug(slug); err != nil {
		return nil, err
	}

	files, err := collectRegularFiles(cleanSrc)
	if err != nil {
		return nil, err
	}
	hubDir, err := adapter.SkillsDir()
	if err != nil {
		return nil, err
	}
	dstDir := filepath.Join(hubDir, slug)
	if err := ensureNotSymlinkDir(dstDir); err != nil {
		return nil, err
	}
	if _, _, err := writeRegularFiles(files, dstDir, true); err != nil {
		return nil, err
	}
	return lookupSkill(adapter, slug)
}

// PlatformImportResult summarizes bulk importing discovered skills from one or all platforms into the hub.
type PlatformImportResult struct {
	Platform string   `json:"platform"`
	Imported []string `json:"imported"`
	Skipped  []string `json:"skipped,omitempty"`
	Errors   []string `json:"errors,omitempty"`
}

// ImportFromPlatform copy-imports all non-hub skills discovered under platformID (or "all")
// into the amb hub directory.
func ImportFromPlatform(ctx context.Context, adapter platform.Adapter, platformID string) (*PlatformImportResult, error) {
	return ImportSelected(ctx, adapter, platformID, nil)
}

// ImportSelected restricts a bulk import to visible slug/agent pairs when provided.
// Resolve paths against a fresh scan so hidden or newly discovered skills are skipped.
func ImportSelected(ctx context.Context, adapter platform.Adapter, platformID string, sources map[string]string) (*PlatformImportResult, error) {
	platformID = strings.ToLower(strings.TrimSpace(platformID))
	if platformID == "" {
		return nil, fmt.Errorf("platform is required")
	}

	scanResp, err := ScanComputer(ctx, adapter)
	if err != nil {
		return nil, err
	}

	res := &PlatformImportResult{
		Platform: platformID,
		Imported: []string{},
	}

	for _, sk := range scanResp.Skills {
		source := platformID
		if sources != nil {
			selected, ok := sources[sk.Slug]
			if !ok || selected == "" || selected == "all" || (platformID != "all" && selected != platformID) {
				continue
			}
			source = selected
		}
		dir := sk.SourcePath
		if source != "all" {
			dir = sk.SourcePaths[source]
			if dir == "" {
				continue
			}
		}
		if sk.InHub {
			res.Skipped = append(res.Skipped, sk.Slug)
			continue
		}

		var impErr error
		if strings.TrimSpace(dir) != "" {
			_, impErr = ImportFromPath(adapter, dir, sk.Slug)
		} else {
			_, impErr = ImportFromAgent(adapter, sk.Slug, platformID)
		}
		if impErr != nil {
			res.Errors = append(res.Errors, fmt.Sprintf("%s: %v", sk.Slug, impErr))
			continue
		}
		res.Imported = append(res.Imported, sk.Slug)
	}

	return res, nil
}

// ListWithCustomRoots merges standard List results with any extra custom-agent skill directories.
func ListWithCustomRoots(adapter platform.Adapter, customRoots map[string]string) (*ListResponse, error) {
	listed, err := List(adapter)
	if err != nil || len(customRoots) == 0 {
		return listed, err
	}
	home, _ := adapter.HomeDir()
	merged := make(map[string]*SkillInfo, len(listed.Skills))
	for i := range listed.Skills {
		cp := listed.Skills[i]
		cp.Agents = append([]string(nil), cp.Agents...)
		merged[cp.Slug] = &cp
	}

	for id, rawDir := range customRoots {
		id = strings.ToLower(strings.TrimSpace(id))
		rawDir = strings.TrimSpace(rawDir)
		if id == "" || rawDir == "" {
			continue
		}
		if (rawDir == "~" || strings.HasPrefix(rawDir, "~/") || strings.HasPrefix(rawDir, `~\`)) && home != "" {
			if rawDir == "~" {
				rawDir = home
			} else {
				rawDir = filepath.Join(home, filepath.FromSlash(rawDir[2:]))
			}
		}
		found, err := scanSkillsRoot(filepath.Clean(rawDir))
		if err != nil {
			continue
		}
		for slug, info := range found {
			if cur, ok := merged[slug]; ok {
				cur.addSource(id, info.SourcePath)
			} else {
				info.InHub = false
				info.addSource(id, info.SourcePath)
				merged[slug] = info
			}
		}
	}

	out := make([]SkillInfo, 0, len(merged))
	for _, info := range merged {
		if info.Agents == nil {
			info.Agents = []string{}
		}
		out = append(out, *info)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].InHub != out[j].InHub {
			return out[i].InHub
		}
		return out[i].Slug < out[j].Slug
	})
	listed.Skills = out
	return listed, nil
}

func shouldSkipWalkDir(home, hubDir, fullPath, name string, depth int) bool {
	if skipWalkDirNames[name] {
		return true
	}
	if hubDir != "" && isWithinDir(hubDir, fullPath) {
		return true
	}
	if depth == 1 && skipHomeTopLevelDirs[name] {
		return true
	}

	libDir := filepath.Join(home, "Library")
	if depth == 2 && filepath.Dir(fullPath) == libDir && name != "Application Support" {
		return true
	}
	appSupDir := filepath.Join(libDir, "Application Support")
	if depth == 3 && filepath.Dir(fullPath) == appSupDir && skipAppSupportDirs[name] {
		return true
	}

	if fullPath == filepath.Join(home, "go", "pkg") {
		return true
	}
	if fullPath == filepath.Join(home, ".gemini", "antigravity", "brain") {
		return true
	}
	return false
}

func classifySkillSource(home string, coreTargets map[string]string, extraRoots []extraHarnessSkillRoot, cur string) string {
	for agent, root := range coreTargets {
		if root != "" && isWithinDir(filepath.Clean(root), cur) {
			return agent
		}
	}
	for _, r := range extraRoots {
		if r.rel != "" && isWithinDir(filepath.Clean(r.rel), cur) {
			return r.id
		}
	}
	slash := filepath.ToSlash(cur)
	switch {
	case strings.Contains(slash, "/.agents/"):
		return "agents"
	case strings.Contains(slash, "/.claude/"):
		return "claude"
	case strings.Contains(slash, "/.codex/"):
		return "codex"
	case strings.Contains(slash, "/.gemini/"):
		return "gemini"
	case strings.Contains(slash, "/.cursor/"):
		return "cursor"
	default:
		return "local"
	}
}

func normalizeDiscoveredSlug(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		ch := s[i]
		switch {
		case (ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9') || ch == '_' || ch == '-':
			b.WriteByte(ch)
		case ch == ' ' || ch == '.':
			b.WriteByte('-')
		}
	}
	out := strings.Trim(b.String(), "-_")
	for strings.Contains(out, "--") {
		out = strings.ReplaceAll(out, "--", "-")
	}
	if len(out) > 64 {
		out = strings.TrimRight(out[:64], "-_")
	}
	return out
}

func isWithinDir(base, target string) bool {
	if base == "" || target == "" {
		return false
	}
	rel, err := filepath.Rel(filepath.Clean(base), filepath.Clean(target))
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func appendUniqueString(slice []string, val string) []string {
	if val == "" {
		return slice
	}
	for _, existing := range slice {
		if existing == val {
			return slice
		}
	}
	return append(slice, val)
}
