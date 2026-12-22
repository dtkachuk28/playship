// Package cli defines the playship command tree.
package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/oauth2"
	"golang.org/x/term"

	"github.com/dtkachuk28/playship/internal/auth"
	"github.com/dtkachuk28/playship/internal/config"
	"github.com/dtkachuk28/playship/internal/keychain"
	"github.com/dtkachuk28/playship/internal/output"
	"github.com/dtkachuk28/playship/internal/play"
)

// Environment variables read by the CLI (credentials are in package auth).
const (
	EnvPackage = "PLAYSHIP_PACKAGE"
	EnvOutput  = "PLAYSHIP_OUTPUT"
	EnvProfile = "PLAYSHIP_PROFILE"
	EnvDebug   = "PLAYSHIP_DEBUG"
	// EnvBaseURL points the client at another API root (tests, proxies).
	EnvBaseURL = "PLAYSHIP_API_BASE_URL"
	// EnvReportingBaseURL does the same for the Play Developer Reporting
	// API, which serves Android vitals.
	EnvReportingBaseURL = "PLAYSHIP_REPORTING_API_BASE_URL"
	// EnvStorageBaseURL does the same for the Cloud Storage API, where
	// Play Console's bulk reports are.
	EnvStorageBaseURL = "PLAYSHIP_STORAGE_API_BASE_URL"
	// EnvPolicy limits what playship may do: full, no-production, dry-run or
	// read-only.
	EnvPolicy = "PLAYSHIP_POLICY"
)

// Exit codes.
const (
	ExitOK    = 0
	ExitError = 1
	ExitUsage = 2
	ExitAuth  = 3
	ExitAPI   = 4
	// ExitTimeout means a wait ran out of time before reaching its target.
	ExitTimeout = 5
	// ExitPolicy means the policy in force refused the action.
	ExitPolicy = 6
	// ExitThreshold means a vitals metric was above its limit: --fail-above,
	// or a releases watch limit.
	ExitThreshold = 7
	// ExitDifferences means metadata diff --check completed and found changes.
	ExitDifferences = 8
	// ExitLint means a local file check reported errors or, in
	// strict mode, warnings.
	ExitLint = 9
)

// Streams are the process's standard streams, injectable for tests.
type Streams struct {
	In  io.Reader
	Out io.Writer
	Err io.Writer
	// IsTerminal reports whether Out is an interactive terminal.
	IsTerminal bool
	// ErrIsTerminal reports whether Err is an interactive terminal, which
	// can show upload progress.
	ErrIsTerminal bool
	// Keychain is the credential store for --keychain profiles. Nil means
	// the system keychain; tests supply an in-memory one.
	Keychain keychain.Store
	// Sleep pauses between polls. Nil means a real, cancellable sleep;
	// tests supply one that returns at once.
	Sleep func(context.Context, time.Duration) error
	// Now returns the current time. Nil means the real clock.
	Now func() time.Time
}

// app carries global flags and lazily built dependencies.
type app struct {
	Streams
	version string

	pkg            string
	format         string
	pretty         bool
	profile        string
	serviceAccount string
	debug          bool

	cfg       *config.Config
	client    *play.Client
	reporting *play.Client
	storage   *play.Client
	tokens    oauth2.TokenSource
	source    auth.Source
}

// usageError marks mistakes in how a command was invoked (exit code 2).
type usageError struct{ msg string }

// Flags can come from untrusted file names. Keep diagnostics on one line
// and escape the legacy workflow command prefix even in parser errors.
// https://github.com/actions/runner/blob/main/src/Runner.Common/ActionCommand.cs
var logLineEscapes = strings.NewReplacer("\r", `\r`, "\n", `\n`, "##[", `#\x23[`)

func (e *usageError) Error() string { return logLineEscapes.Replace(e.msg) }

func usagef(format string, args ...any) error {
	return &usageError{msg: fmt.Sprintf(format, args...)}
}

// authError marks missing or unusable credentials (exit code 3).
type authError struct{ err error }

func (e *authError) Error() string { return e.err.Error() }
func (e *authError) Unwrap() error { return e.err }

// Execute runs the CLI and returns the process exit code.
func Execute(version string) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	streams := Streams{
		In:            os.Stdin,
		Out:           os.Stdout,
		Err:           os.Stderr,
		IsTerminal:    term.IsTerminal(int(os.Stdout.Fd())),
		ErrIsTerminal: term.IsTerminal(int(os.Stderr.Fd())),
	}
	return Run(ctx, version, streams, os.Args[1:])
}

// Run executes the command line in args against the given streams.
func Run(ctx context.Context, version string, streams Streams, args []string) int {
	root := NewRootCmd(version, streams)
	root.SetArgs(args)
	err := root.ExecuteContext(ctx)
	if err == nil {
		return ExitOK
	}
	fmt.Fprintf(streams.Err, "Error: %s\n", err)
	var policyErr *play.PolicyError
	if errors.As(err, &policyErr) {
		fmt.Fprintf(streams.Err, "Hint: %s\n", policyHint)
	}
	var apiErr *play.APIError
	if errors.As(err, &apiErr) {
		if hint := apiErr.Hint(); hint != "" {
			fmt.Fprintf(streams.Err, "Hint: %s\n", hint)
		}
	}
	return exitCode(err)
}

func exitCode(err error) int {
	var (
		usage    *usageError
		authErr  *authError
		apiErr   *play.APIError
		tokenErr *oauth2.RetrieveError
		timeout  *timeoutError
		policy   *play.PolicyError
		limit    *thresholdError
		doctor   *doctorFailure
	)
	switch {
	case errors.As(err, &doctor):
		return doctor.code
	case errors.As(err, &policy):
		return ExitPolicy
	case errors.As(err, &limit):
		return ExitThreshold
	case errors.Is(err, errMetadataDifferences):
		return ExitDifferences
	case errors.Is(err, errMetadataLint), errors.Is(err, errNotesLint), errors.Is(err, errBuildLint):
		return ExitLint
	case errors.As(err, &usage):
		return ExitUsage
	case errors.As(err, &timeout):
		return ExitTimeout
	case errors.As(err, &authErr), errors.As(err, &tokenErr):
		return ExitAuth
	case errors.As(err, &apiErr):
		if apiErr.PermissionDenied() {
			return ExitAuth
		}
		return ExitAPI
	}
	return ExitError
}

// NewRootCmd builds the command tree.
func NewRootCmd(version string, streams Streams) *cobra.Command {
	a := &app{Streams: streams, version: version}

	root := &cobra.Command{
		Use:   "playship",
		Short: "Manage Android apps on Google Play from the command line",
		Long: `playship publishes and manages Android apps through the Google Play
Developer API: upload builds, manage tracks and staged rollouts, update
store listings and screenshots, and reply to reviews.

Output is JSON when piped and a table in a terminal. Commands that change
what is live on Google Play require --confirm, or --dry-run to validate
the change without applying it.

Get started:
  playship auth login --service-account key.json --package com.example.app
  playship tracks list
  playship publish --aab app.aab --track internal --confirm`,
		Version:           version,
		SilenceUsage:      true,
		SilenceErrors:     true,
		Args:              cobra.ArbitraryArgs,
		PersistentPreRunE: a.validateFlags,
		RunE:              groupRun,
	}
	root.SetIn(streams.In)
	root.SetOut(streams.Out)
	root.SetErr(streams.Err)
	root.SetFlagErrorFunc(func(_ *cobra.Command, err error) error { return &usageError{msg: err.Error()} })
	root.SetVersionTemplate("playship {{.Version}}\n")

	pf := root.PersistentFlags()
	pf.StringVarP(&a.pkg, "package", "p", "", "application package name, e.g. com.example.app (env "+EnvPackage+")")
	pf.StringVarP(&a.format, "output", "o", "", "output format: json or table (default: table in a terminal, json otherwise; env "+EnvOutput+")")
	pf.BoolVar(&a.pretty, "pretty", false, "indent JSON output")
	pf.StringVar(&a.profile, "profile", "", "named profile to use (env "+EnvProfile+")")
	pf.StringVar(&a.serviceAccount, "service-account", "", "path to a service account key file (overrides profile and environment)")
	pf.BoolVar(&a.debug, "debug", false, "log HTTP requests to stderr (env "+EnvDebug+")")

	root.AddCommand(
		newAuthCmd(a),
		newDoctorCmd(a),
		newEditsCmd(a),
		newTracksCmd(a),
		newReleasesCmd(a),
		newPublishCmd(a),
		newBuildsCmd(a),
		newBundlesCmd(a),
		newApksCmd(a),
		newExpansionFilesCmd(a),
		newGeneratedAPKsCmd(a),
		newSystemAPKsCmd(a),
		newDeviceTierConfigsCmd(a),
		newAppRecoveryCmd(a),
		newDataSafetyCmd(a),
		newInternalSharingCmd(a),
		newListingsCmd(a),
		newMetadataCmd(a),
		newImagesCmd(a),
		newDetailsCmd(a),
		newTestersCmd(a),
		newReviewsCmd(a),
		newSubscriptionsCmd(a),
		newProductsCmd(a),
		newCatalogCmd(a),
		newPricingCmd(a),
		newAppsCmd(a),
		newOrdersCmd(a),
		newExternalTransactionsCmd(a),
		newReportsCmd(a),
		newPurchasesCmd(a),
		newVitalsCmd(a),
		newUsersCmd(a),
		newGrantsCmd(a),
		newAPICmd(a),
		newMCPCmd(a),
		newVersionCmd(a),
	)
	applyStability(root)
	return root
}

// group returns a command that only holds subcommands.
func group(use, short, long string) *cobra.Command {
	return &cobra.Command{
		Use:         use,
		Short:       short,
		Long:        long,
		Args:        cobra.ArbitraryArgs,
		RunE:        groupRun,
		Annotations: map[string]string{groupAnnotation: "true"},
	}
}

// groupRun prints help for a bare group and rejects unknown subcommands, so
// that a typo fails instead of exiting 0.
func groupRun(cmd *cobra.Command, args []string) error {
	if len(args) > 0 {
		return usagef("unknown command %q for %q; run `%s --help`", args[0], cmd.CommandPath(), cmd.CommandPath())
	}
	return cmd.Help()
}

// noArgs rejects positional arguments with a usage error.
func noArgs(cmd *cobra.Command, args []string) error {
	if len(args) > 0 {
		return usagef("%q takes no positional arguments, got %q", cmd.CommandPath(), args[0])
	}
	return nil
}

// config loads the config file once.
func (a *app) config() (*config.Config, error) {
	if a.cfg == nil {
		cfg, err := config.Load()
		if err != nil {
			return nil, err
		}
		a.cfg = cfg
	}
	return a.cfg, nil
}

// activeProfile returns the selected profile, if any.
func (a *app) activeProfile() (config.Profile, string, error) {
	cfg, err := a.config()
	if err != nil {
		return config.Profile{}, "", err
	}
	name := a.profile
	if name == "" {
		name = os.Getenv(EnvProfile)
	}
	p, resolved, ok := cfg.Resolve(name)
	if !ok && resolved != "" {
		return config.Profile{}, "", usagef("profile %q not found; run `playship auth list`", resolved)
	}
	return p, resolved, nil
}

// packageName resolves the app's package: flag, environment, then profile.
func (a *app) packageName() (string, error) {
	pkg, err := a.configuredPackage()
	if err != nil {
		return "", err
	}
	if pkg == "" {
		return "", usagef("no package name: pass --package, set %s, or save one with `playship auth login --package`", EnvPackage)
	}
	return pkg, nil
}

// configuredPackage is packageName for commands that can do without one.
func (a *app) configuredPackage() (string, error) {
	if a.pkg != "" {
		return a.pkg, nil
	}
	if p := os.Getenv(EnvPackage); p != "" {
		return p, nil
	}
	profile, _, err := a.activeProfile()
	if err != nil {
		return "", err
	}
	return profile.Package, nil
}

// api returns an authenticated API client.
func (a *app) api(ctx context.Context) (*play.Client, error) {
	if a.client != nil {
		return a.client, nil
	}
	profile, name, err := a.activeProfile()
	if err != nil {
		return nil, err
	}
	return a.connect(ctx, a.authOptions(name, profile))
}

// reportingAPI returns an authenticated client for the Play Developer
// Reporting API. It uses the same credentials and policy as api.
func (a *app) reportingAPI(ctx context.Context) (*play.Client, error) {
	if a.reporting != nil {
		return a.reporting, nil
	}
	if _, err := a.api(ctx); err != nil {
		return nil, err
	}
	base := os.Getenv(EnvReportingBaseURL)
	if base == "" {
		base = play.DefaultReportingBaseURL
	}
	a.reporting = a.newClient(ctx, a.tokens, base)
	return a.reporting, nil
}

// storageAPI returns an authenticated client for the Cloud Storage API. It
// uses the same credentials and policy as api.
func (a *app) storageAPI(ctx context.Context) (*play.Client, error) {
	if a.storage != nil {
		return a.storage, nil
	}
	if _, err := a.api(ctx); err != nil {
		return nil, err
	}
	base := os.Getenv(EnvStorageBaseURL)
	if base == "" {
		base = play.DefaultStorageBaseURL
	}
	a.storage = a.newClient(ctx, a.tokens, base)
	return a.storage, nil
}

// keychain returns the credential store for --keychain profiles.
func (a *app) keychain() keychain.Store {
	if a.Keychain != nil {
		return a.Keychain
	}
	return keychain.System()
}

func (a *app) authOptions(name string, profile config.Profile) auth.Options {
	return auth.Options{
		FlagPath:        a.serviceAccount,
		ProfilePath:     profile.ServiceAccount,
		ProfileKeychain: profile.Keychain,
		ProfileCommand:  profile.KeyCommand,
		ProfileName:     name,
		Keychain:        a.keychain(),
	}
}

// connect resolves credentials and builds the API client from them.
func (a *app) connect(ctx context.Context, opts auth.Options) (*play.Client, error) {
	// A policy that cannot be read stops everything, with the reason, before
	// any credentials are used.
	if _, err := a.policy(); err != nil {
		return nil, err
	}
	ts, src, err := auth.Resolve(ctx, opts)
	if errors.Is(err, auth.ErrNoCredentials) {
		return nil, &authError{err: errors.New("no credentials found; run `playship auth login --service-account <key.json>` or set " + auth.EnvServiceAccountPath)}
	}
	if err != nil {
		return nil, &authError{err: err}
	}
	a.client, a.tokens, a.source = a.newClient(ctx, ts, os.Getenv(EnvBaseURL)), ts, src
	return a.client, nil
}

const policyHint = "The policy is set by " + EnvPolicy + " or by the profile (`playship auth status` shows which). It is there on purpose; if this action is really wanted, the person who set the policy has to lift it."

// checkTrackPolicy refuses a change to a track the policy protects, before
// anything is sent.
func (a *app) checkTrackPolicy(track string) error {
	policy, err := a.policy()
	if err != nil {
		return err
	}
	return policy.CheckTrack(track)
}

// policy returns the policy in force: the stricter of the environment's and
// the active profile's. Neither can loosen the other, and no flag can
// loosen either. An unreadable policy is an error, never "allow".
func (a *app) policy() (play.Policy, error) {
	env, err := play.ParsePolicy(os.Getenv(EnvPolicy))
	if err != nil {
		return "", usagef("%s: %v", EnvPolicy, err)
	}
	profile, name, err := a.activeProfile()
	if err != nil {
		return "", err
	}
	fromProfile, err := play.ParsePolicy(profile.Policy)
	if err != nil {
		return "", usagef("profile %q: %v", name, err)
	}
	return play.Stricter(env, fromProfile), nil
}

// requireApply refuses, before any request, a command whose change takes
// effect at once when the policy allows only reading or rehearsing.
func (a *app) requireApply(action string) error {
	policy, err := a.policy()
	if err != nil {
		return err
	}
	if !policy.AllowsApply() {
		return &play.PolicyError{Policy: policy, Action: action}
	}
	return nil
}

// newClient builds an API client that authenticates with ts. An empty
// baseURL means the Play Developer API.
func (a *app) newClient(ctx context.Context, ts oauth2.TokenSource, baseURL string) *play.Client {
	client := play.New(oauth2.NewClient(ctx, ts), baseURL, "playship/"+a.version)
	// Fail closed: if the policy cannot be read, allow nothing but reads.
	client.Policy = play.PolicyReadOnly
	if p, err := a.policy(); err == nil {
		client.Policy = p
	}
	if a.debug || envBool(EnvDebug) {
		client.Debug = a.Err
	}
	return client
}

func envBool(name string) bool {
	switch strings.ToLower(os.Getenv(name)) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

// A blank shell variable must not select the default account, app, edit
// or release. Check before a command can use credentials or write files.
func (a *app) validateFlags(cmd *cobra.Command, _ []string) error {
	names := []string{"profile", "service-account", "developer", "bucket", "edit", "track", "status"}
	authCommand := cmd.Parent() != nil && cmd.Parent().Name() == "auth"
	if authCommand {
		names = append(names, "name", "policy", "key-command")
	}
	// auth update --package="" explicitly clears the saved package.
	if !(authCommand && cmd.Name() == "update" && a.pkg == "") {
		names = append(names, "package")
	}
	for _, name := range names {
		if f := cmd.Flags().Lookup(name); f != nil && f.Changed && strings.TrimSpace(f.Value.String()) == "" {
			return usagef("--%s cannot be blank", name)
		}
	}
	return a.resolveOutput(cmd)
}

// Use StringArray flags for selectors so pflag cannot discard a blank
// occurrence. Keep empty entries for validation, including a trailing comma.
func splitList(values []string) []string {
	var out []string
	for _, v := range values {
		for part := range strings.SplitSeq(v, ",") {
			out = append(out, strings.TrimSpace(part))
		}
	}
	return out
}

func nonBlankList(flag string, values []string) ([]string, error) {
	items := splitList(values)
	if contains(items, "") {
		return nil, usagef("--%s cannot contain a blank value", flag)
	}
	return items, nil
}

// Resolve the format before a command can commit a change or write files.
func (a *app) resolveOutput(cmd *cobra.Command) error {
	if !cmd.Flags().Changed("output") {
		a.format = os.Getenv(EnvOutput)
		if a.format == "" {
			a.format = output.JSON
			if a.IsTerminal {
				a.format = output.Table
			}
			return nil
		}
	}
	format, err := output.ParseFormat(a.format)
	if err != nil {
		return usagef("%v", err)
	}
	a.format = format
	return nil
}

// tableFunc builds a table from a decoded API response.
type tableFunc func(obj play.Object) *output.TableData

// print writes a JSON object response in the selected format. A nil table
// function renders the object as a field/value table.
func (a *app) print(raw json.RawMessage, table tableFunc) error {
	if a.format == output.JSON {
		return output.WriteJSON(a.Out, raw, a.pretty)
	}
	obj, err := play.DecodeObject(nonEmpty(raw))
	if err != nil {
		return err
	}
	if table == nil {
		return output.KeyValue(obj).Write(a.Out)
	}
	return table(obj).Write(a.Out)
}

// printValue marshals a locally built value and prints it.
func (a *app) printValue(v any, table tableFunc) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return a.print(raw, table)
}

func nonEmpty(raw []byte) []byte {
	if len(strings.TrimSpace(string(raw))) == 0 {
		return []byte("{}")
	}
	return raw
}

// notef writes a status line to stderr, keeping stdout machine-readable.
func (a *app) notef(format string, args ...any) {
	fmt.Fprintf(a.Err, format+"\n", args...)
}

// noteReviewState says, after a release was committed, how to see whether
// it is available yet. Committing does not make a release live: Google Play
// may review it first, and meanwhile the track reports the release's own
// status, such as "completed", which says nothing about the review.
func (a *app) noteReviewState(f *editFlags, track string) {
	if f.dryRun || f.editID != "" {
		return
	}
	a.notef("A committed release can still be in review. To see its state: playship releases status --track %s", track)
}

// editFlags are the flags shared by commands that work inside an edit.
type editFlags struct {
	mutating         bool
	editID           string
	confirm          bool
	dryRun           bool
	notSentForReview bool
	errorIfInReview  bool
}

// register adds the edit flags to cmd. Mutating commands also get the
// --confirm / --dry-run safety gate and the commit options.
func (f *editFlags) register(cmd *cobra.Command, mutating bool) {
	f.mutating = mutating
	fl := cmd.Flags()
	if !mutating {
		fl.StringVar(&f.editID, "edit", "", "read from this open edit instead of the live app state")
		return
	}
	fl.StringVar(&f.editID, "edit", "", "stage the change in this open edit instead of committing it")
	fl.BoolVar(&f.confirm, "confirm", false, "apply the change to Google Play")
	fl.BoolVar(&f.dryRun, "dry-run", false, "validate the change with Google Play, then discard it")
	f.registerCommit(cmd)
}

func (f *editFlags) registerCommit(cmd *cobra.Command) {
	fl := cmd.Flags()
	fl.BoolVar(&f.notSentForReview, "changes-not-sent-for-review", false, "commit without sending the changes for review; send them later from Play Console")
	fl.BoolVar(&f.errorIfInReview, "error-if-in-review", false, "fail instead of cancelling changes that are already in review")
}

func (f *editFlags) commitOptions() play.CommitOptions {
	opts := play.CommitOptions{ChangesNotSentForReview: f.notSentForReview}
	if f.errorIfInReview {
		opts.ChangesInReviewBehavior = play.ErrorIfInReview
	}
	return opts
}

// check validates the flag combination before any network call is made.
func (f *editFlags) check() error {
	if !f.mutating {
		return nil
	}
	if f.editID != "" {
		if f.confirm || f.dryRun || f.notSentForReview || f.errorIfInReview {
			return usagef("--edit stages the change without committing, so it cannot be combined with --confirm, --dry-run or commit options; commit later with `playship edits commit`")
		}
		return nil
	}
	if f.confirm && f.dryRun {
		return usagef("--confirm and --dry-run are mutually exclusive")
	}
	if !f.confirm && !f.dryRun {
		return usagef("this command changes your app on Google Play: pass --confirm to apply it, --dry-run to validate it without applying, or --edit <id> to stage it in an open edit")
	}
	return nil
}

// checkEdit can also check a planned write before a command opens a
// separate edit to read the track.
func (a *app) checkEdit(f *editFlags) error {
	if err := f.check(); err != nil {
		return err
	}
	// Say no before opening an edit. The client would refuse the same
	// request later; this is the clearer and cheaper place to stop.
	policy, err := a.policy()
	if err != nil {
		return err
	}
	if f.mutating {
		switch {
		case !policy.AllowsDryRun():
			return &play.PolicyError{Policy: policy, Action: "this command changes Google Play, and only reading is allowed"}
		case !policy.AllowsApply() && !f.dryRun:
			return &play.PolicyError{Policy: policy, Action: "changes can only be rehearsed; run this command with --dry-run"}
		}
	}
	return nil
}

// editFunc does a command's work inside an edit.
type editFunc func(ctx context.Context, c *play.Client, pkg, editID string) (json.RawMessage, error)

// withEdit runs fn inside an edit and finishes the edit appropriately:
//
//   - --edit given: fn runs in that edit, which is left open.
//   - read-only command: a temporary edit is opened and then deleted.
//   - --dry-run: a temporary edit is opened, validated and deleted.
//   - --confirm: a temporary edit is opened and committed.
//
// If fn fails or the commit is refused, a temporary edit is deleted.
func (a *app) withEdit(ctx context.Context, f *editFlags, fn editFunc) (json.RawMessage, error) {
	if err := a.checkEdit(f); err != nil {
		return nil, err
	}
	pkg, err := a.packageName()
	if err != nil {
		return nil, err
	}
	c, err := a.api(ctx)
	if err != nil {
		return nil, err
	}
	if f.editID != "" {
		return fn(ctx, c, pkg, f.editID)
	}

	editID, _, err := c.InsertEdit(ctx, pkg)
	if err != nil {
		return nil, err
	}
	discard := func() {
		// Use a fresh context so cleanup still runs after Ctrl-C.
		cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		if err := c.DeleteEdit(cctx, pkg, editID); err != nil {
			a.notef("Warning: could not delete temporary edit %s: %v", editID, err)
		}
	}

	raw, err := fn(ctx, c, pkg, editID)
	if err != nil {
		discard()
		return nil, err
	}
	switch {
	case !f.mutating:
		discard()
	case f.dryRun:
		_, verr := c.ValidateEdit(ctx, pkg, editID)
		discard()
		if verr != nil {
			return nil, fmt.Errorf("validation failed: %w", verr)
		}
		a.notef("Dry run: Google Play accepted the change; nothing was applied.")
	default:
		if _, err := c.CommitEdit(ctx, pkg, editID, f.commitOptions()); err != nil {
			// Leave the edit alone if the commit may still be under way.
			var unknown *play.CommitUnknownError
			if !errors.As(err, &unknown) {
				discard()
			}
			return nil, err
		}
		a.notef("Committed edit %s.", editID)
	}
	return raw, nil
}
