# AGENTS.md — Repository Map for `amb`

`amb` is a local-only Go MCP hub and setup manager for Claude Code, Codex CLI, Gemini CLI, OpenCode, and Hermes Agent across Windows, macOS, and Linux.

## Repo Layout
- `cmd/amb/main.go` — CLI entrypoint (`serve`, `ui`, `init`, `install`, `uninstall`, `doctor`, `rules`, `env`, `secret`, `plugin`, `project`, `approve`, `export`, `import`, `version`).
- `cmd/amb-desktop/` — Wails desktop application using the embedded settings UI.
- `internal/platform/` — OS adapters (`paths_darwin.go`, `paths_linux.go`, `paths_windows.go`), environment and running-process scanners, agent CLI catalog and help routes, sandbox adapters, and cross-platform OS keychain (`secrets.go`). **All OS-specific logic belongs here.**
- `internal/registry/` — Private `config.yaml` schema, atomic load/save, and portable `export`/`import` (excluding secrets and local tokens).
- `internal/pool/` — Tool pool aggregator, lazy-loading meta-tools (`amb_ping`, `amb_search`, `amb_describe`, `amb_call`, `amb_env`, `amb_agent_help`, `amb_rules`, `amb_memory_*`), upstream MCP client pooling, and fallbacks.
- `internal/wrapper/` — Allowlisted command/script wrapper (`command.go`) and OpenAPI spec wrapper (`openapi.go`).
- `internal/installer/` — Per-agent adapters (`claude.go`, `codex.go`, `gemini.go`, `opencode.go`, `hermes.go`) with `--dry-run`, timestamped backups, merge-never-overwrite, and `uninstall`.
- `internal/hub/` — Offline MCP server and skill catalog.
- `internal/plugins/` — Plugin bundles, indexes, import and lifecycle management.
- `internal/projects/` — Project profiles, handoffs and skill training.
- `internal/supervision/` — Local Codex student selection and session control.
- `internal/skills/` — Local skill discovery, storage and synchronization.
- `internal/rules/` — Copy/marker-block rules sync (no symlinks).
- `internal/permissions/` — Allowlist, denylist, and risky-tool approval checks.
- `internal/audit/` — Append-only JSONL tool call audit logger.
- `internal/memory/` — Local shared memory notes store (strictly passive notes, never commands).
- `internal/doctor/` — Local diagnostics (`amb doctor`).
- `web/` — Embedded localhost-only settings page with Bearer token authentication.
- `skills/amb/SKILL.md` — Agent instructions embedded by `skills/embed.go` for the catalog and setup.

## Core Rules
- Keep `amb` strictly local-only (`127.0.0.1` / `localhost` only, Bearer token required for HTTP).
- Never touch agent logins/tokens, never make LLM API calls, never launch AI CLIs for inference.
- Never overwrite unrelated keys or comments in user agent configs (merge only, with backups).
- Never use symlinks for rules sync.
- Run `go test ./...` before finishing any change.
