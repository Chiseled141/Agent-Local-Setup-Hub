# amb — Agent Local Setup Hub

**Set up your tools, rules, and memory once. Every AI agent on every computer uses them.**

`amb` is a local-only Go MCP hub and setup manager for **Claude Code**, **Codex CLI**, and **Gemini CLI** across **Windows, macOS, and Linux**.

---

## Principles

- **Local only**: Runs on your machine and binds strictly to `127.0.0.1` / `localhost` (with Bearer token auth for HTTP).
- **Never touches logins**: Each agent keeps its own account; `amb` never reads or stores provider tokens.
- **No model calls & no AI CLI launching**: Agents call `amb`, never the other way around.
- **Merge, never overwrite**: Adds `amb` to existing JSON/TOML agent configs with timestamped backups and leaves everything else untouched.
- **Cross-platform without fragile hacks**: Single Go binary, OS-specific logic isolated in `internal/platform/`, and marker-based file sync (no symlinks) for rules.

---

## What It Does

### Core MCP Hub (v0.1 + v1)
- **Tool pool & server registry**: Aggregates upstream MCP servers, allowlisted command wrappers, and OpenAPI wrappers behind one MCP endpoint (`amb serve`).
- **Lazy loading**: Exposes compact meta-tools (`amb_ping`, `amb_search`, `amb_describe`, `amb_call`) instead of dumping every tool schema into every agent's context window.
- **Safe installer**: Auto-detects Claude Code (`~/.claude.json`), Codex CLI (`~/.codex/config.toml`), and Gemini CLI (`~/.gemini/settings.json`), supporting `--dry-run`, timestamped backups, official `<agent> mcp add` commands, and clean `amb uninstall`.
- **Permissions**: Allowlist, denylist, and explicit `approved=true` gating for risky tools.
- **Agent skill**: Includes [skills/amb/SKILL.md](skills/amb/SKILL.md) so agents know when and how to use `amb`.

### Local Setup & Wrappers (v2)
- **Allowlisted command & OpenAPI wrappers**: Wrap local CLI tools (no general shell execution) and OpenAPI specs; missing tools on another computer show as `unavailable here` instead of crashing.
- **Rules sync**: Syncs one preferences block into Claude, Codex, and Gemini rules files using managed markers (never symlinks, never overwrites personal rules).
- **Environment map**: Scans OS, architecture, and installed developer tools by category (`amb env` / `amb_env`).
- **Doctor, audit log & OS keychain secrets**: `amb doctor` diagnostics, append-only JSONL audit log for every tool call, and OS keychain storage (`amb secret set KEY VALUE`, referenced as `${secret:KEY}`).
- **Fallbacks**: Automatically falls back to secondary tools when a primary tool is unavailable or fails.
- **Portable transfer**: `amb export` and `amb import` move rules, servers, wrappers, permissions, and optional memory notes between computers without ever exporting secrets or local HTTP tokens.
- **Localhost settings UI**: `amb ui` serves an embedded web UI on `http://127.0.0.1:4317`.

---

## Quick Start

### One-command install

**macOS / Linux:**
```sh
sh -c "$(curl -fsSL https://raw.githubusercontent.com/Chiseled141/Agent-Local-Setup-Hub/main/scripts/install.sh)"
```

**Windows (PowerShell):**
```powershell
irm https://raw.githubusercontent.com/Chiseled141/Agent-Local-Setup-Hub/main/scripts/install.ps1 | iex
```

**Or build from source:**
```sh
go build -o amb ./cmd/amb
./amb init
./amb install --dry-run
./amb install
./amb doctor
```

---

## CLI Reference

| Command | Description |
| --- | --- |
| `amb init` | Create starter `config.yaml` in your OS config folder |
| `amb serve` | Run the MCP server over stdio (add `--http` for localhost Streamable HTTP) |
| `amb ui` | Launch the embedded localhost settings page |
| `amb install [--dry-run] [--all] [--sync-rules]` | Register `amb` in Claude Code, Codex CLI, and Gemini CLI |
| `amb uninstall [--dry-run] [--remove-rules]` | Remove `amb` from agent configs cleanly |
| `amb doctor [--json]` | Diagnose config, agents, wrapper availability, and audit log |
| `amb rules <sync\|remove> [--dry-run]` | Sync shared preferences to agent rules files |
| `amb env [--json]` | Display detected local environment map |
| `amb secret <set\|check\|delete> <KEY> [VALUE]` | Manage secrets in your OS keychain |
| `amb export [--out file.yaml] [--include-memory]` | Export portable setup (no secrets/tokens) |
| `amb import <file.yaml>` | Import portable setup on another computer |

See [config.example.yaml](config.example.yaml) for a full configuration example.

---

## Terms Notice

`amb` is an independent local utility. It never pools accounts, reads provider credentials, or invokes AI models on your behalf. Users remain responsible for following the terms of service of each AI provider (Anthropic, OpenAI, Google, etc.) they use.

## License

[MIT](LICENSE)
