# Contributing to playship

Thanks for helping. Bug reports, documentation fixes and new commands are all welcome, and you do not need a Play Console account to contribute: the test suite runs against a fake API server.

## Getting set up

You need Go 1.26 or newer.

```bash
git clone https://github.com/dtkachuk28/playship.git
cd playship
make build     # ./bin/playship
make check     # formatting, vet, go.mod, tests and docs: everything CI runs
make hooks     # optional: run these checks automatically, see below
```

Other targets: `make test`, `make fmt`, `make lint`, `make docs`. Run `make help` for the list.

### Git hooks

`make hooks` points this clone at the hooks in [.githooks](.githooks). It is optional and you only need to run it once.

- **pre-commit** looks only at what is staged: it refuses private keys, checks `gofmt`, and checks that `docs/COMMANDS.md` matches the commands. It takes about a second.
- **pre-push** runs `make check`.

To skip a hook once, pass `--no-verify` to `git commit` or `git push`. To turn the hooks off, run `git config --unset core.hooksPath`.

## How the code is organised

```
cmd/playship/            main: wires the version and calls cli.Execute
internal/cli/           one file per command group; flags, validation, output
internal/play/          API client: requests, uploads, edits, release rules
internal/auth/          credential resolution
internal/config/        profiles on disk
internal/keychain/      system keychain storage (macOS)
internal/metadata/      listing and release-notes files
internal/output/        JSON and table rendering
internal/tools/gendocs/ generates docs/COMMANDS.md
plugins/playship/       Claude Code plugin: skills and the MCP server config
.claude-plugin/         marketplace file that lets Claude Code install the plugin
```

`internal/play` knows nothing about flags or terminals. `internal/cli` holds no HTTP details beyond paths.

## Design rules

These keep the tool predictable. Please follow them in new code.

1. **The Google API is the source of truth.** Take paths, parameters and field names from the [discovery document](https://androidpublisher.googleapis.com/$discovery/rest?version=v3) or the [API reference](https://developers.google.com/android-publisher/api-ref/rest), and behaviour from Google's guides. Android vitals use a second API with its own [discovery document](https://playdeveloperreporting.googleapis.com/$discovery/rest?version=v1beta1). Link the page you relied on in a comment when a rule is not obvious.
2. **JSON output is the API response, unmodified.** Do not rename or drop fields. Commands that combine several calls return an object that nests the raw responses.
3. **Anything that changes Google Play is gated.** Commands that work inside an edit use `editFlags.register(cmd, true)` and `withEdit`, which gives them `--confirm`, `--dry-run` and `--edit` for free. Commands that act immediately, such as `reviews reply`, take their own `--confirm`.
4. **Validate before the first network call.** A bad flag should fail with exit code 2 and make no requests. Return `usagef(...)` for these.
5. **Never prompt.** The tool must work unattended. Every input is a flag or an environment variable.
6. **stdout is for results, stderr for everything else.** Use `a.print` for results and `a.notef` for status lines.
7. **Flags, not positional arguments,** with the same names everywhere: `--track`, `--language`, `--version-code`, `--file`.
8. **Never log or store secrets.** Profiles record where a key is (a path, the keychain, a command), not the key. Never put a secret in a command-line argument or an error message.

## Adding a command

Most commands are a thin mapping from flags to one API call. A read-only command inside an edit looks like this:

```go
func newCountryAvailabilityCmd(a *app) *cobra.Command {
	var track string
	flags := &editFlags{}
	cmd := &cobra.Command{
		Use:   "get",
		Short: "Show the countries a track is available in",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := requireTrack(track); err != nil {
				return err
			}
			raw, err := a.withEdit(cmd.Context(), flags, func(ctx context.Context, c *play.Client, pkg, editID string) (json.RawMessage, error) {
				return c.Do(ctx, http.MethodGet, play.EditPath(pkg, editID, "countryAvailability", track), nil, nil)
			})
			if err != nil {
				return err
			}
			return a.print(raw, nil)
		},
	}
	cmd.Flags().StringVar(&track, "track", "", "track identifier")
	flags.register(cmd, false) // true for a command that changes something
	return cmd
}
```

Then:

1. Register it in `NewRootCmd` in `internal/cli/root.go`, or in its group.
2. Add a test in `internal/cli/cli_test.go`. `newFakePlay` gives you a fake API; assert the exact requests with `assertCalls` and request bodies with `assertBody`. For a command that changes something, add it to `TestMutationsNeedConfirmation`.
3. Run `make docs` and commit the updated `docs/COMMANDS.md` and `docs/surface.txt`. A new command is experimental until it is added to `stableCommands` in `internal/cli/stability.go`; [docs/STABILITY.md](docs/STABILITY.md) says when that is.
4. Add a line to the README if it is a headline feature.
5. To offer it to AI assistants, add a row to the table in `internal/cli/mcp_tools.go` and list it in `docs/MCP.md`. `TestMCPToolTableMatchesCommands` checks the row against the command.
6. If a skill in `plugins/playship/skills` should teach it, add it there. `TestPluginSkillCommandsExist` fails when a skill shows a command or flag that does not exist, so renaming a flag means updating the skills too.

Passing `nil` as the table function to `a.print` renders a field/value table. Pass a function to pick columns for lists.

## Changing a stable command

[docs/STABILITY.md](docs/STABILITY.md) promises that a stable command's name, flags, defaults and exit codes keep working. `docs/surface.txt` is a generated snapshot of all of that, and `make docs` compares the program with it:

- Adding a command, a flag or an exit code is fine. The snapshot changes, and the change is in your pull request for a reviewer to see.
- Taking something away from a stable command stops `make docs` with a list of what broke. Add the new form beside the old one, keep the old one working with a warning on stderr, and remove it in a later release.
- If a break really is meant, run `ALLOW_BREAKING=1 make docs` and say so in the pull request, so that it reaches the release notes.

## Explaining a Google Play error

When Google Play returns a message that does not say what is wrong, add an entry to `KnownErrors` in `internal/play/known_errors.go`: a fragment of the message to match, the message itself as the example, the real cause, the next step, and where the message was seen. Then run `make docs` to regenerate `docs/ERRORS.md`.

- Quote the message exactly. Do not write one from memory; use one you received, or link the public report that quotes it.
- Match on the most specific fragment that will not change, in lowercase.
- Put specific entries before general ones; the first match wins.
- Say what is wrong and what to do, in plain sentences. Do not blame permissions unless that is the cause: Google reports many unrelated refusals with the status `PERMISSION_DENIED`.

## Tests

- Tests must never contact Google. Use `httptest` servers; `run` in `cli_test.go` points the client at one and refuses real network access otherwise.
- Prefer table-driven tests.
- Test behaviour through the command line where you can: flags in, API requests and output out.
- If you have a Play Console account, trying your change with `--dry-run` against a real app is very helpful. Say so in the pull request, and never paste credentials or tokens.

## Pull requests

- Keep each pull request to one change. Small ones are reviewed faster.
- Explain what the change does and how you tested it.
- `make check` must pass.
- New behaviour needs a test. Bug fixes should come with a test that fails without the fix.
- Use clear commit messages. A short prefix such as `feat:`, `fix:` or `docs:` helps the changelog but is not required.

By contributing you agree that your contribution is licensed under the [MIT License](LICENSE).

## Releases

Maintainers tag a version and CI publishes it. [docs/RELEASING.md](docs/RELEASING.md) describes the process, and the optional secrets that switch on signed macOS binaries and the Homebrew cask.

## Reporting bugs and asking for features

Open an [issue](https://github.com/dtkachuk28/playship/issues). For bugs, include the command you ran, the output with `--debug`, the `playship version` output, and what you expected. Remove package names or other details you would rather keep private.

Report security problems privately; see [SECURITY.md](SECURITY.md).
