# playship plugin for AI assistants

Skills and tools for shipping Android apps to Google Play with [playship](https://github.com/dtkachuk28/playship). The same folder is a plugin for Claude Code, Codex (and the ChatGPT desktop app) and Google Antigravity.

## Install

The plugin drives the `playship` CLI, so install that first and sign in ([instructions](https://github.com/dtkachuk28/playship#install)). Then add the plugin to your assistant.

**Claude Code**, from a shell, or `/plugin install playship --marketplace dtkachuk28/playship` inside it:

```bash
claude plugin install playship --marketplace dtkachuk28/playship
```

**Codex and the ChatGPT desktop app**, which share plugins:

```bash
codex plugin marketplace add dtkachuk28/playship
codex plugin add playship@playship
```

**Google Antigravity:**

```bash
agy plugin install https://github.com/dtkachuk28/playship/tree/main/plugins/playship
```

**Skills only, for other assistants.** The skills follow the [Agent Skills](https://agentskills.io) format, so installers for it can copy them from this repository, for example `npx skills add dtkachuk28/playship` (not tested here). Connect the tools separately with your assistant's MCP settings; see [docs/MCP.md](https://github.com/dtkachuk28/playship/blob/main/docs/MCP.md#set-it-up).

ChatGPT on the web and on phones cannot use the plugin: they only reach tools hosted on the internet, and `playship` runs on your machine with your credentials.

### If the tools do not appear

The skills load as soon as the plugin is installed. The tools need the `playship` command: the plugin starts `playship mcp`, and if `playship` is not on your `PATH` the server cannot start. In Claude Code, `claude mcp list` shows it:

```
plugin:playship:playship: playship mcp - ✘ Failed to connect
```

Install playship, check that `playship --version` answers in a new shell, and run `claude mcp list` again; it should say `✔ Connected`. Claude Code remembers a failed start for some minutes, so a session opened right after the fix can still be without the tools. Reconnect the server with `/mcp` in that session, or open a new one a little later.

## What you get

**Skills**, which teach the assistant how to do the work properly:

| Skill | Use it for |
| --- | --- |
| `playship-setup` | Installing playship, creating and inviting a service account, saving credentials |
| `playship-cli-usage` | Commands, flags, output, the dry-run and confirm gates, Google Play's limits |
| `playship-release-flow` | Publishing a build to a track, as a full release, staged rollout or draft |
| `playship-rollout-management` | Widening, halting, resuming and completing a rollout; promoting between tracks |
| `playship-metadata-sync` | Keeping the store listing, screenshots and graphics in files |
| `playship-release-notes` | Writing "What's new" text within Google Play's limit, per language |
| `playship-app-health` | Crash and ANR rates, startup and rendering, top crashes with stack traces, failing a CI job on a bad number |
| `playship-reviews` | Reading and summarising this week's reviews, drafting and posting replies |
| `playship-products-and-pricing` | Subscriptions, base plans, offers and one-time products; a price in every region |
| `playship-orders-and-purchases` | Looking up a customer's order or purchase, voided purchases, refunds and cancellations |
| `playship-reports` | Downloading and reading Play Console's monthly reports: installs, ratings, store performance, earnings |
| `playship-access-management` | Who has access to the account and its apps; inviting, limiting and removing users |
| `playship-troubleshooting` | Permission errors, quota errors, reused version codes, stuck releases |

**The playship MCP server**, which gives the assistant structured tools for the same commands. The plugin starts it in its default mode: the assistant can read everything and dry-run changes, and cannot apply anything. A dry run is a real check: Google Play validates the change and then discards it.

## Letting the assistant apply changes

The plugin never does this for you. If you want the assistant to ship, register the server yourself with applying allowed, and it takes the place of the plugin's:

```bash
claude mcp add playship -- playship mcp --allow-apply     # Claude Code
codex mcp add playship -- playship mcp --allow-apply      # Codex
```

Even then every change is a dry run unless a call explicitly asks to apply. See [docs/MCP.md](https://github.com/dtkachuk28/playship/blob/main/docs/MCP.md).

## What is in this folder

| File | Read by |
| --- | --- |
| `skills/` | Every assistant |
| `.claude-plugin/plugin.json`, `.mcp.json` | Claude Code |
| `plugin.json`, `mcp.json` ([Agent Plugins](https://agent-plugins.org) format) | Codex, the ChatGPT desktop app, Antigravity |
| `mcp_config.json` | Antigravity, until it reads `mcp.json` by default |

The three MCP files start the same server, `playship mcp`, and a test keeps them in agreement.
