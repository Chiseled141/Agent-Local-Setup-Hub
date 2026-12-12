package hub

import (
	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/skills"
)

// Catalog holds curated, offline-first MCP server and skill templates
// that users can browse and add to their local amb configuration.
type Catalog struct {
	Presets    []Preset        `json:"presets"`
	MCPServers []MCPTemplate   `json:"mcp_servers"`
	Skills     []SkillTemplate `json:"skills"`
}

// Preset references catalog entries. Applying one edits a draft only.
type Preset struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Servers     []string `json:"servers"`
	Skills      []string `json:"skills"`
	ReadOnlyGit bool     `json:"read_only_git,omitempty"`
	Approval    []string `json:"require_approval,omitempty"`
}

// MCPTemplate describes a curated upstream MCP server configuration.
type MCPTemplate struct {
	ID             string            `json:"id"`
	Title          string            `json:"title"`
	Category       string            `json:"category"`
	Description    string            `json:"description"`
	Icon           string            `json:"icon"`
	Mono           bool              `json:"mono"`
	Transport      string            `json:"transport"`
	Command        string            `json:"command,omitempty"`
	Args           []string          `json:"args,omitempty"`
	URL            string            `json:"url,omitempty"`
	Env            map[string]string `json:"env,omitempty"`
	Headers        map[string]string `json:"headers,omitempty"`
	TimeoutSeconds int               `json:"timeout_seconds,omitempty"`
	RequiresConfig bool              `json:"requires_config"`
	ConfigHint     string            `json:"config_hint,omitempty"`
	Tags           []string          `json:"tags,omitempty"`
}

// SkillTemplate describes a curated reusable SKILL.md bundle for the local hub.
type SkillTemplate struct {
	Slug        string   `json:"slug"`
	Name        string   `json:"name"`
	Category    string   `json:"category"`
	Description string   `json:"description"`
	Icon        string   `json:"icon,omitempty"`
	Content     string   `json:"content"`
	Tags        []string `json:"tags,omitempty"`
}

// DefaultCatalog returns amb's built-in offline catalog of popular MCP servers and skills.
func DefaultCatalog() Catalog {
	return Catalog{
		Presets: []Preset{
			{Name: "Web Development", Description: "Build web features and test them in a browser.", Servers: []string{"github", "playwright", "context7"}, Skills: []string{"api-design", "test-author", "refactor-safely"}},
			{Name: "Code Review", Description: "Review patches with read-only access to the git server.", Servers: []string{"git"}, Skills: []string{"code-review", "root-cause-debug"}, ReadOnlyGit: true},
			{Name: "Database", Description: "Require approval for every SQLite and PostgreSQL tool call.", Servers: []string{"sqlite", "postgres"}, Skills: []string{"test-author"}, Approval: []string{"mcp:sqlite:*", "mcp:postgres:*"}},
			{Name: "Research", Description: "Fetch pages and look up documentation. Choose saved notes to share in the editor.", Servers: []string{"fetch", "context7"}, Skills: []string{"docs-sync"}},
		},
		MCPServers: []MCPTemplate{
			{
				ID:             "filesystem",
				Title:          "Filesystem",
				Category:       "Files & Git",
				Description:    "Scoped local file operations.",
				Icon:           "/icons/mcp.svg",
				Mono:           true,
				Transport:      "stdio",
				Command:        "npx",
				Args:           []string{"-y", "@modelcontextprotocol/server-filesystem", "/path/to/workspace"},
				RequiresConfig: true,
				ConfigHint:     "Replace /path/to/workspace with the folder you want agents to access",
				Tags:           []string{"files", "local", "official"},
			},
			{
				ID:             "github",
				Title:          "GitHub",
				Category:       "Files & Git",
				Description:    "Repos, PRs, issues, and code search.",
				Icon:           "/icons/github.svg",
				Mono:           true,
				Transport:      "stdio",
				Command:        "npx",
				Args:           []string{"-y", "@modelcontextprotocol/server-github"},
				Env:            map[string]string{"GITHUB_PERSONAL_ACCESS_TOKEN": "${secret:GITHUB_TOKEN}"},
				RequiresConfig: true,
				ConfigHint:     "Store GITHUB_TOKEN via \"amb secret set GITHUB_TOKEN\" or set the env var",
				Tags:           []string{"git", "pr", "issues"},
			},
			{
				ID:             "git",
				Title:          "Git",
				Category:       "Files & Git",
				Description:    "Local Git history, diffs, status, and branches.",
				Icon:           "/icons/git.svg",
				Mono:           false,
				Transport:      "stdio",
				Command:        "uvx",
				Args:           []string{"mcp-server-git", "--repository", "/path/to/repo"},
				RequiresConfig: true,
				ConfigHint:     "Point --repository to your local Git repository path",
				Tags:           []string{"git", "vcs", "local"},
			},
			{
				ID:             "gitlab",
				Title:          "GitLab",
				Category:       "Files & Git",
				Description:    "GitLab projects, merge requests, and pipelines.",
				Icon:           "/icons/gitlab.svg",
				Mono:           false,
				Transport:      "stdio",
				Command:        "npx",
				Args:           []string{"-y", "@modelcontextprotocol/server-gitlab"},
				Env:            map[string]string{"GITLAB_PERSONAL_ACCESS_TOKEN": "${secret:GITLAB_TOKEN}"},
				RequiresConfig: true,
				ConfigHint:     "Store GITLAB_TOKEN via \"amb secret set GITLAB_TOKEN\" or set the env var",
				Tags:           []string{"git", "mr", "ci"},
			},
			{
				ID:             "context7",
				Title:          "Context7 Docs",
				Category:       "Web & Docs",
				Description:    "Version-specific library docs and examples.",
				Icon:           "/icons/mcp.svg",
				Mono:           true,
				Transport:      "stdio",
				Command:        "npx",
				Args:           []string{"-y", "@upstash/context7-mcp"},
				RequiresConfig: false,
				Tags:           []string{"docs", "libraries", "reference"},
			},
			{
				ID:             "playwright",
				Title:          "Playwright Browser",
				Category:       "Web & Docs",
				Description:    "Browser automation using accessibility snapshots.",
				Icon:           "/icons/mcp.svg",
				Mono:           true,
				Transport:      "stdio",
				Command:        "npx",
				Args:           []string{"-y", "@playwright/mcp@latest"},
				RequiresConfig: false,
				Tags:           []string{"browser", "testing", "dom"},
			},
			{
				ID:             "fetch",
				Title:          "Web Fetch",
				Category:       "Web & Docs",
				Description:    "Fetch web pages as Markdown.",
				Icon:           "/icons/mcp.svg",
				Mono:           true,
				Transport:      "stdio",
				Command:        "uvx",
				Args:           []string{"mcp-server-fetch"},
				RequiresConfig: false,
				Tags:           []string{"http", "markdown", "docs"},
			},
			{
				ID:             "sequential-thinking",
				Title:          "Sequential Thinking",
				Category:       "Thinking",
				Description:    "Step-by-step problem decomposition and planning.",
				Icon:           "/icons/mcp.svg",
				Mono:           true,
				Transport:      "stdio",
				Command:        "npx",
				Args:           []string{"-y", "@modelcontextprotocol/server-sequential-thinking"},
				RequiresConfig: false,
				Tags:           []string{"reasoning", "planning"},
			},
			{
				ID:             "memory",
				Title:          "Knowledge Graph Memory",
				Category:       "Thinking",
				Description:    "Local entity-relation graph for project concepts.",
				Icon:           "/icons/mcp.svg",
				Mono:           true,
				Transport:      "stdio",
				Command:        "npx",
				Args:           []string{"-y", "@modelcontextprotocol/server-memory"},
				RequiresConfig: false,
				Tags:           []string{"graph", "notes", "local"},
			},
			{
				ID:             "sqlite",
				Title:          "SQLite",
				Category:       "Databases",
				Description:    "Query and inspect local SQLite databases.",
				Icon:           "/icons/sqlite.svg",
				Mono:           false,
				Transport:      "stdio",
				Command:        "uvx",
				Args:           []string{"mcp-server-sqlite", "--db-path", "/path/to/database.db"},
				RequiresConfig: true,
				ConfigHint:     "Set --db-path to your local SQLite database file",
				Tags:           []string{"sql", "db", "local"},
			},
			{
				ID:             "postgres",
				Title:          "PostgreSQL",
				Category:       "Databases",
				Description:    "Read-only PostgreSQL schema and SQL queries.",
				Icon:           "/icons/mcp.svg",
				Mono:           true,
				Transport:      "stdio",
				Command:        "npx",
				Args:           []string{"-y", "@modelcontextprotocol/server-postgres", "postgresql://localhost/mydb"},
				RequiresConfig: true,
				ConfigHint:     "Replace the PostgreSQL connection URI with your local database",
				Tags:           []string{"sql", "postgres", "db"},
			},
			{
				ID:             "docker",
				Title:          "Docker",
				Category:       "DevOps",
				Description:    "Local containers, images, volumes, and compose.",
				Icon:           "/icons/docker.svg",
				Mono:           false,
				Transport:      "stdio",
				Command:        "uvx",
				Args:           []string{"docker-mcp"},
				RequiresConfig: false,
				Tags:           []string{"containers", "devops", "local"},
			},
		},
		Skills: []SkillTemplate{
			{
				Slug:        "amb",
				Name:        "amb Local Hub",
				Category:    "Hub",
				Description: "Discover and invoke pooled amb tools.",
				Icon:        "/icons/amb-icon.svg",
				Content:     skills.DefaultAmbSkillMD,
				Tags:        []string{"hub", "mcp", "builtin"},
			},
			{
				Slug:        "code-review",
				Name:        "PR & Code Review",
				Category:    "Code Quality",
				Description: "Review diffs for correctness, security, and regressions.",
				Tags:        []string{"review", "diff", "quality"},
				Content: `---
name: PR & Code Review
description: Structured review focused on correctness, security, edge cases, and regressions before nitpicks.
---

# PR & Code Review

Review changes in strict priority order:

1. **Correctness & Edge Cases**: Check null/empty inputs, boundary conditions, race conditions, resource cleanup, and error handling.
2. **Security & Boundaries**: Flag injection risks, hardcoded secrets, broken auth checks, path traversal, or unsafe deserialization.
3. **Behavioral Regressions**: Verify existing invariants and public contracts remain intact unless intentionally updated.
4. **Tests & Verification**: Confirm new behavior and failure modes are covered by focused assertions, not only happy paths.

Report findings concisely with file paths, concrete failure scenarios, and minimal suggested fixes.
`,
			},
			{
				Slug:        "root-cause-debug",
				Name:        "Root-Cause Debugging",
				Category:    "Debugging",
				Description: "Reproduce bugs, isolate root causes, and verify fixes.",
				Tags:        []string{"debug", "triage", "logs"},
				Content: `---
name: Root-Cause Debugging
description: Reproduce systematically, isolate the underlying cause with minimal checks, and verify the fix.
---

# Root-Cause Debugging

Never patch symptoms blindly. Follow this loop:

1. **Reproduce reliably**: Identify the exact command, input, and environment where the failure occurs.
2. **Narrow the fault line**: Trace state from entrypoint to failure using targeted logs or a minimal failing test.
3. **Explain why**: Identify the root assumption that failed before writing any production fix.
4. **Fix & Lock**: Apply the minimal root fix, add a regression test that failed prior to the fix, and re-run the full suite.
`,
			},
			{
				Slug:        "test-author",
				Name:        "Unit & Regression Tests",
				Category:    "Code Quality",
				Description: "Deterministic tests for happy, error, and edge paths.",
				Tags:        []string{"tests", "tdd", "coverage"},
				Content: `---
name: Unit & Regression Tests
description: Write fast, deterministic tests covering happy paths, error paths, and edge cases.
---

# Unit & Regression Tests

Design tests so regressions fail loudly and clearly:

- **Follow repo conventions**: Use the existing test runner, table-driven patterns, and assertion style.
- **Test observable behavior**: Assert outputs, state transitions, and error contracts rather than private implementation details.
- **Cover boundaries**: Empty inputs, invalid payloads, permission denials, and concurrent access where relevant.
- **Stay deterministic**: Avoid arbitrary sleeps, network dependencies, or shared mutable state across test cases.
`,
			},
			{
				Slug:        "refactor-safely",
				Name:        "Safe Refactoring",
				Category:    "Workflow",
				Description: "Deduplicate and simplify code in verified steps.",
				Tags:        []string{"refactor", "cleanup"},
				Content: `---
name: Safe Refactoring
description: Restructure duplicated or complex code in small verified steps without changing behavior.
---

# Safe Refactoring

1. **Verify baseline first**: Run existing tests before touching structure.
2. **Extract cleanly**: Deduplicate repeated logic into single-purpose helpers with shallow nesting and early returns.
3. **Preserve contracts**: Keep external APIs, CLI flags, error messages, and config formats backward compatible.
4. **Stay scoped**: Leave unrelated code untouched and re-run tests after each cohesive step.
`,
			},
			{
				Slug:        "commit-changelog",
				Name:        "Commits & Release Notes",
				Category:    "Workflow",
				Description: "Draft commit messages and changelog entries from diffs.",
				Tags:        []string{"git", "release", "changelog"},
				Content: `---
name: Commits & Release Notes
description: Summarize git diffs into clear Conventional Commit messages and crisp changelog entries.
---

# Commits & Release Notes

When preparing commits or release summaries:

- Inspect staged and unstaged diffs first so descriptions match exact code changes.
- Use clear imperative commit titles (` + "`feat:`" + `, ` + "`fix:`" + `, ` + "`refactor:`" + `, ` + "`docs:`" + `, ` + "`test:`" + `) under 72 characters.
- Explain **why** a change was made when it is not obvious from the diff alone.
- Group changelog bullets by Added, Changed, Fixed, and Verified without inventing unverified results.
`,
			},
			{
				Slug:        "api-design",
				Name:        "API & Schema Design",
				Category:    "Code Quality",
				Description: "Consistent HTTP endpoints, validation, and JSON schemas.",
				Tags:        []string{"api", "http", "json"},
				Content: `---
name: API & Schema Design
description: Design consistent HTTP endpoints, request validation, and backward-compatible JSON schemas.
---

# API & Schema Design

- Keep endpoints REST-consistent with explicit HTTP methods (` + "`GET`" + `, ` + "`POST`" + `, ` + "`PUT`" + `, ` + "`DELETE`" + `) and proper ` + "`4xx`/`5xx`" + ` status codes.
- Bound request body reads (` + "`MaxBytesReader`" + ` or framework limits) and validate all caller-controlled fields early.
- Preserve existing JSON field names; add new optional fields with ` + "`omitempty`" + ` rather than breaking existing clients.
- Document request and response contracts alongside tests that lock status codes and error messages.
`,
			},
			{
				Slug:        "docs-sync",
				Name:        "Documentation Sync",
				Category:    "Docs",
				Description: "Keep READMEs, CLI help, and comments accurate.",
				Tags:        []string{"docs", "readme"},
				Content: `---
name: Documentation Sync
description: Keep READMEs, CLI help text, and comments aligned with actual code behavior.
---

# Documentation Sync

Whenever CLI commands, endpoints, config keys, or workflows change:

1. Verify every documented command, flag, path, and symbol name against the current codebase.
2. Update examples concisely without deleting unrelated existing explanations.
3. Prefer accurate, runnable snippets over aspirational descriptions.
`,
			},
		},
	}
}
