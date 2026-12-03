# playship plugin for Claude Code

Skills and tools for shipping Android apps to Google Play with [playship](https://github.com/dtkachuk28/playship).

## Install

The plugin drives the `playship` CLI, so install that first and sign in ([instructions](https://github.com/dtkachuk28/playship#install)). Then, in Claude Code:

```
/plugin install playship --marketplace dtkachuk28/playship
```

Or from a shell:

```bash
claude plugin install playship --marketplace dtkachuk28/playship
```

## What you get

**Skills**, which teach Claude how to do the work properly:

| Skill | Use it for |
| --- | --- |
| `playship-setup` | Installing playship, creating and inviting a service account, saving credentials |
| `playship-cli-usage` | Commands, flags, output, the dry-run and confirm gates, Google Play's limits |
| `playship-release-flow` | Publishing a build to a track, as a full release, staged rollout or draft |
| `playship-rollout-management` | Widening, halting, resuming and completing a rollout; promoting between tracks |
| `playship-metadata-sync` | Keeping the store listing, screenshots and graphics in files |
| `playship-release-notes` | Writing "What's new" text within Google Play's limit, per language |
| `playship-troubleshooting` | Permission errors, quota errors, reused version codes, stuck releases |

**The playship MCP server**, which gives Claude structured tools for the same commands. The plugin starts it in its default mode: Claude can read everything and dry-run changes, and cannot apply anything. A dry run is a real check: Google Play validates the change and then discards it.

## Letting Claude apply changes

The plugin never does this for you. If you want Claude to ship, register the server yourself with applying allowed, and it takes the place of the plugin's:

```bash
claude mcp add playship -- playship mcp --allow-apply
```

Even then every change is a dry run unless a call explicitly asks to apply. See [docs/MCP.md](https://github.com/dtkachuk28/playship/blob/main/docs/MCP.md).

## Without the plugin

The skills are plain `SKILL.md` files under [`skills/`](skills), and the server is `playship mcp`, so both work with other assistants that support agent skills or MCP.
