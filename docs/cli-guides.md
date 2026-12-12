# Local CLI guides

Call `amb_env` to find installed CLI candidates. The scan never runs them. Check the executable path before asking for help, especially for short names such as `pi` or `cn`. A name match cannot verify the publisher.

Pass the detected ID to `amb_agent_help`. For example, `{"agent":"opencode","topic":"mcp","query":"add"}` requests the MCP guide and searches the result for “add”. Omit the topic to search the overview. Search is a case-insensitive literal match inside the hub. Search terms never become CLI arguments.

The hub advertises its supported routes in `help_topics` and returns the same list as `topics` with each guide. These lists describe the hub's fixed commands. An older installation may lack a command. If a topic fails, try the overview. A CLI that cannot start in a temporary home or requires an interactive terminal may provide no guide. The hub never retries with the user's credentials.

## Dedicated help routes

The four locally tested CLIs are Codex, Antigravity, Claude Code and Qoder. The remaining routes below are based on published documentation or source and tested with simulated executables. The [route table](../internal/platform/agent_help.go) lists every permitted topic.

| CLI | Example help request |
| --- | --- |
| Codex | `codex help mcp` |
| Antigravity | `agy help conversations` |
| Claude Code | `claude mcp --help` |
| Qoder | `qodercli skills --help` |
| [OpenCode](https://opencode.ai/docs/cli/commands/) | `opencode mcp --help` |
| [Gemini](https://github.com/google-gemini/gemini-cli/blob/main/packages/cli/src/config/config.ts) | `gemini extensions --help` |
| [Hermes](https://github.com/NousResearch/hermes-agent/blob/main/skills/autonomous-ai-agents/hermes-agent/references/cli-reference.md) | `hermes skills --help` |
| [Kimi](https://github.com/MoonshotAI/kimi-cli/blob/main/src/kimi_cli/cli/mcp.py) | `kimi mcp --help` |
| [Goose](https://goose-docs.ai/docs/guides/goose-cli-commands/) | `goose session --help` |
| [Kilo](https://kilo.ai/docs/code-with-ai/platforms/cli-reference) | `kilo help models` |
| [OpenClaw](https://docs.openclaw.ai/cli) | `openclaw sessions --help` |
| [GitHub Copilot](https://docs.github.com/en/copilot/reference/copilot-cli-reference/cli-command-reference) | `copilot help permissions` |
| [Kiro](https://kiro.dev/docs/cli/reference/cli-commands/) | `kiro-cli --help-all` for topic `all` |
| [Cursor](https://forum.cursor.com/t/cursor-agent-mcp-exits-with-status-1/153191) | `cursor-agent mcp --help` |
| [Cline](https://github.com/cline/cline/blob/main/docs/cli/cli-reference.mdx) | `cline mcp --help` |
| [Factory Droid](https://docs.factory.com/droid-exec/overview) | `droid exec --help` |
| [Pi](https://docs.pi.dev/latest/cli) | `pi config --help` |
| [Crush](https://github.com/charmbracelet/crush/blob/main/internal/cmd/root.go) | `crush help session` |
| [Warp Oz](https://docs.warp.dev/agents/cli/oz-cli/troubleshooting) | `oz help` for the overview and `oz help agent run` for a topic |

## Searchable overview only

These entries use `--help` and local search. No extra subcommand arguments are enabled.

- [Aider](https://aider.chat/docs/config/options.html), [Amp](https://ampcode.com/docs/cli), [Auggie](https://www.augmentcode.com/changelog/cli-0-22-0-release-notes)
- [CodeBuddy](https://www.codebuddy.ai/docs/cli/reference), [Continue](https://docs.continue.dev/cli/quickstart), [DeepSeek Harness](https://github.com/deepseek-ai/deepseek-harness/blob/master/docs/cli-help.md)
- [Junie](https://junie.jetbrains.com/docs/parameters.html), [Mistral Vibe](https://github.com/mistralai/mistral-vibe/releases), [OpenHands](https://github.com/OpenHands/docs/blob/main/openhands/usage/cli/command-reference.mdx), [Qwen Code](https://github.com/QwenLM/qwen-code/blob/main/docs/users/configuration/settings.md)
