# amb — Agent Local Setup Hub

Agent Hub (`amb`) is a local MCP server and desktop app for macOS, Windows, and Linux. Connect your coding agents once, then switch between saved hubs for different kinds of work. Each hub groups MCP servers, plugins, skills, saved notes, and tool permissions. **One hub is active at a time.**

| What you want to do | Where to start |
| --- | --- |
| Set up tools for a repository | [Create a hub](#create-an-mcp-hub) from scratch or combine [templates](#hub-templates). |
| Find and copy skills between agents | [Filter, import, and sync skills](#filter-import-and-sync-skills). |
| Continue a task in another agent | [Leave a handoff](#hand-off-an-unfinished-project) in the active hub. |
| Turn a successful task into a skill | [Train and test a reusable skill](#teach-a-repeatable-task). |
| Find installed agent commands | [Read local CLI guides](#discover-agent-clis-and-read-their-guides). |

Built-in registration supports Claude Code, Codex CLI, Gemini CLI, OpenCode, and Hermes Agent. The CLI scanner recognizes additional tools. Live student control requires a running Codex CLI app-server and a local socket. Handoffs work without connecting a student.

## Get started

From this checkout, install the CLI using the Go version declared in [go.mod](go.mod). Make sure your Go binary directory is on your `PATH`.

```sh
go install ./cmd/amb
amb init
amb install --dry-run
amb install
```

The dry run previews which detected agents will receive an `amb serve` entry. Reconnect your agent so it picks up the new MCP tools.

Open the **Agent Hub** desktop app, or run `amb ui` and open the localhost address it prints. The browser settings page uses the bearer token printed in that terminal. Both settings interfaces use the same local configuration.

<details>
<summary>Install the published CLI without a checkout</summary>

The install scripts use `go install`, initialize the configuration, and preview agent registration. They require Go and its binary directory on your `PATH`. Run `amb install` afterward to apply the preview.

**macOS or Linux**

```sh
sh -c "$(curl -fsSL https://raw.githubusercontent.com/Chiseled141/Agent-Local-Setup-Hub/main/scripts/install.sh)"
```

**Windows PowerShell**

```powershell
irm https://raw.githubusercontent.com/Chiseled141/Agent-Local-Setup-Hub/main/scripts/install.ps1 | iex
```

</details>

### Run the desktop app from source

With the native build dependencies for Wails v2 installed, run the following from the repository root.

```sh
go run -tags desktop,production ./cmd/amb-desktop
```

The desktop app and `amb ui` are separate settings interfaces. Quitting the desktop app leaves any terminal you started with `amb ui` or `amb serve --http` running. Stop those processes with Ctrl+C in their terminals. Agents manage their own stdio connections.

## Create an MCP hub

1. Open **MCP Hub → My hubs → Create MCP hub** and name the hub. Start empty or choose **Use current setup**.
2. Pick installed plugins, standalone MCP servers and skills. Each plugin brings its own servers. The management links let you add resources and return to your draft.
3. Pick the saved notes that agents can search, or share all current and future notes. New hubs start with no notes selected. The Memory page still shows the complete local library. New agent notes go there and must be selected for a restricted hub.
4. Optionally block pooled tools or require approval using comma-separated patterns such as `cmd:*` or `*write*`. Global restrictions remain in force. Add a folder and shared rules if needed.
5. Choose **Create hub**, then **Activate**. Activation switches servers and plugins, applies the memory and permission settings, and syncs selected skills and rules to configured targets. It leaves previously copied skills in place. After editing the active hub, choose **Apply changes**.

Existing projects appear under **My hubs** and retain shared memory until you change their selection. The CLI keeps the `amb project` command name. Run `amb project list` to find a hub ID and `amb project use <id>` to activate it. Deleting the active hub removes its handoff and restores global permissions and shared memory access.

### Hub templates

Choose **MCP Hub → Templates** to start a new draft, or **Add template** while creating or editing a hub. Combine templates without duplicating entries. Existing plugins, selected notes, and custom settings stay in the draft. You can remove individual selections before saving.

| Template | MCP servers | Skills and defaults |
| --- | --- | --- |
| Web Development | GitHub, Playwright, Context7 | API design, testing, safe refactoring |
| Code Review | Git | Code review and debugging. Limits the server named `git` to inspection tools. |
| Database | SQLite, PostgreSQL | Testing. Requires approval for `mcp:sqlite:*` and `mcp:postgres:*`. |
| Research | Web Fetch, Context7 | Documentation updates. Choose which notes to share. |

Template restrictions match server names. Check the permission settings if your servers use other names. Choosing a template alone does not install or activate anything. Configure missing components in the editor or browse the individual catalogs under **MCP Servers** and **Skills**. Installing a server updates the current configuration immediately, even if you later cancel the draft.

### Filter, import, and sync skills

1. Open **Skills** and choose **Scan** to discover local skills. Select one or more agent buttons to show skills from any of those sources. Search narrows the results further.
2. **Import visible** copies the matching agent skills into the local hub. **Show all sources** also reveals hub-only skills and other locations without changing your sync targets.
3. Check the selected agents before syncing. **Sync** copies one skill. **Sync all hub skills** copies the entire hub library to those agents, even when a search hides some skills. Clear the target buttons to disable syncing.

## Mentor

### Hand off an unfinished project

Ask your current agent, **“Leave a handoff with our goal, decisions, next step, and how to check the result.”** It reads the active project with `amb_handoff` and publishes a Markdown brief with `amb_distill`. In the next agent, ask **“Read the project handoff and continue.”** Both agents use the same local brief.

### Teach a repeatable task

After a successful task, ask the mentor, **“Teach this task to my other agent.”** With `amb_skill_training`, the mentor saves the prompt, starting point, student model and harness, instructions, and reference checks. In a fresh student session, ask the student to practice that version from the same starting point.

The mentor compares the student's output with the reference, records trial evidence, and can revise the instructions for another attempt. Review the evidence before asking the mentor to publish. Publication requires a recorded passing trial for that specific version. The resulting `SKILL.md` appears in **Skills**, ready to sync to other agents.

## Student Control

1. On macOS or Linux, run `codex app-server --listen unix://` in one terminal. In a second terminal, open the project folder and run `codex --remote unix://`. Keep the server and student chat open.
2. In Agent Hub, open **MCP Hub → Connect student**, choose the running chat, and click **Connect**. If you use a custom socket, expand **Connection settings**, enter its path, and click **Refresh chats**.
3. From your mentor's chat, ask **“Check what the student is doing.”** The mentor uses `amb_supervise` to observe visible output and turn status. You can then ask it to **steer** the current turn, or **interrupt** it and send a new prompt once the chat is idle. The student handles its own tool approvals.
4. To change students, select another chat and click **Connect**. Click **Disconnect** to clear the selection. Mentors running the current `amb serve` pick up the change on their next call. A mentor pinned with explicit socket and thread flags keeps its own target.

## Tools and configuration

- **Tool discovery.** Agents use `amb_search`, `amb_describe`, and `amb_call` to find and run pooled MCP tools, allowlisted commands, and OpenAPI operations. The hub supports upstream reconnection, live configuration reloads, and configured fallback tools.
- **Permissions and diagnostics.** Configure allowlists, denylists, argument rules, and optional single-use host approvals. Pooled tool calls write audit entries. Use `amb doctor` for diagnostics and `amb env` for the local environment. Command sandboxing is available through macOS Seatbelt and Linux Bubblewrap.
- **Shared setup.** Saved hubs group servers, plugins, skills, notes, and rules. Rules sync uses managed blocks. Plugin bundles can supply tools and companion skills, and custom indexes let you distribute bundles. See the [agent skill](skills/amb/SKILL.md) for the agent-side workflow.
- **Local storage and transfer.** Agents keep their own logins. The hub stores its tool secrets in the OS keychain and can export portable configuration with optional passive memory notes. Keychain secrets and the local HTTP token stay on the machine. See the [example configuration](config.example.yaml).

## Discover agent CLIs and read their guides

Run `amb env --json` or call `amb_env`. The `agent_clis` array includes each detected CLI's ID, name, command and executable path. The scan checks command names without starting the programs. A match is a candidate based on the executable name. It does not verify identity, sign-in, MCP registration or live control.

| MCP tool | Arguments | Result |
| --- | --- | --- |
| `amb_env` | `{}` | Installed CLI candidates |
| `amb_agent_help` | `{"agent":"qoder"}` | Local `qodercli --help` text and supported topics |
| `amb_agent_help` | `{"agent":"antigravity","topic":"conversations"}` | Antigravity conversation command guide |
| `amb_agent_help` | `{"agent":"codex","topic":"mcp add"}` | Syntax for adding a server, without adding one |
| `amb_agent_help` | `{"agent":"aider","query":"--model"}` | Matching lines in Aider’s installed guide |

Use the ID from `agent_clis`. Only request guides for trusted installations. A guide request starts the detected executable with fixed help arguments in a temporary working directory and home. This is not a sandbox. The hub limits each call to eight seconds and 64 KiB of returned text. Check `help_topics` for the routes supported by the hub. Any guide can be searched locally with `query`, including CLIs with no dedicated topics. See [CLI guides](docs/cli-guides.md) for coverage, sources and version limitations.

The [CLI catalog](internal/platform/agent_clis.go) includes [GitHub Copilot](https://docs.github.com/en/copilot/how-tos/copilot-cli/automate-copilot-cli/run-cli-programmatically), [Kiro](https://kiro.dev/docs/cli/chat/), [Continue](https://docs.continue.dev/cli/quickstart), [Pi](https://docs.pi.dev/latest/quickstart), [Junie](https://junie.jetbrains.com/docs/junie-cli.html), [Vibe](https://docs.mistral.ai/vibe/code/cli/) and [Cursor](https://cursor.com/changelog/cli-jan-08-2026). For Cursor, the scanner prefers `cursor-agent` and accepts `agent` only when its resolved path identifies Cursor.

## CLI Reference

| Command | Description |
| --- | --- |
| `amb init` | Create starter `config.yaml` in your OS config folder |
| `amb serve` | Run the MCP server over stdio (add `--http` for localhost Streamable HTTP) |
| `amb serve --student-socket PATH --student-thread UUID` | Pin this mentor connection to one Codex chat independently of the desktop selection |
| `amb ui` | Launch the embedded localhost settings page |
| `amb install [--dry-run] [--all] [--sync-rules]` | Register `amb` in Claude, Codex, Gemini, OpenCode, and Hermes |
| `amb uninstall [--dry-run] [--remove-rules]` | Remove `amb` from agent configs cleanly |
| `amb doctor [--json]` | Diagnose config, agents, wrapper availability, and audit log |
| `amb rules <sync\|remove> [--dry-run]` | Sync shared preferences to agent rules files |
| `amb env [--json]` | Display detected local environment map |
| `amb secret <set\|check\|delete> <KEY> [VALUE]` | Manage secrets in your OS keychain |
| `amb plugin <list\|add\|enable\|disable\|remove\|init>` | Install, toggle, scaffold, or remove reversible plugin bundles |
| `amb plugin index <list\|add\|remove\|refresh>` | Manage local or remote custom plugin indexes |
| `amb project <list\|create\|capture\|use\|delete>` | Manage saved MCP hubs and activate one by ID |
| `amb approve <list\|grant\|deny> [id]` | Review or grant single-use host approvals |
| `amb export [--out file.yaml] [--include-memory]` | Export portable setup (no secrets/tokens) |
| `amb import <file.yaml>` | Import portable setup on another computer |

## Terms Notice

`amb` is an independent local utility. It never pools accounts, reads provider credentials, or invokes AI models on your behalf. Users remain responsible for following the terms of service of each AI provider (Anthropic, OpenAI, Google, etc.) they use.

## License

[MIT](LICENSE) covers the project code. Bundled third-party assets retain their respective licenses. See the [Highcharts notice](web/scripts/highcharts.js) for the usage chart library.
