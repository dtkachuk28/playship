// Package auth resolves Google credentials for the Play Developer API.
package auth

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"

	"github.com/dtkachuk28/playship/internal/keychain"
)

// Scope is the only OAuth scope the Play Developer API defines.
const Scope = "https://www.googleapis.com/auth/androidpublisher"

// ReportingScope is the scope of the Play Developer Reporting API, which
// serves Android vitals.
const ReportingScope = "https://www.googleapis.com/auth/playdeveloperreporting"

// StorageScope reads Cloud Storage, where Play Console keeps its bulk
// reports. It is the read-only scope: playship never writes to a bucket.
const StorageScope = "https://www.googleapis.com/auth/devstorage.read_only"

// scopes are requested together, so one token works for every service. A
// scope grants nothing by itself: what the account can do is still decided
// by its permissions in Play Console.
var scopes = []string{Scope, ReportingScope, StorageScope}

// Environment variables consulted by Resolve.
const (
	EnvAccessToken        = "PLAYSHIP_ACCESS_TOKEN"
	EnvServiceAccountJSON = "PLAYSHIP_SERVICE_ACCOUNT_JSON"
	EnvServiceAccountPath = "PLAYSHIP_SERVICE_ACCOUNT"
	// EnvKeyCommand is a shell command that prints key file content.
	EnvKeyCommand = "PLAYSHIP_SERVICE_ACCOUNT_COMMAND"

	// envADC is Google's standard variable for a credential file.
	envADC = "GOOGLE_APPLICATION_CREDENTIALS"
)

// ErrNoCredentials means no credential source was found.
var ErrNoCredentials = errors.New("no credentials found")

// Options are the inputs to Resolve, in addition to the environment.
type Options struct {
	// FlagPath is the value of --service-account.
	FlagPath string
	// ProfilePath is the key file path stored in the active profile.
	ProfilePath string
	// ProfileKeychain means the active profile's key is in the keychain,
	// stored under ProfileName.
	ProfileKeychain bool
	// ProfileCommand is the active profile's key command.
	ProfileCommand string
	// ProfileName is the active profile's name.
	ProfileName string
	// Keychain is where ProfileKeychain keys are read from. It is required
	// only when ProfileKeychain is set.
	Keychain keychain.Store
}

// Source describes where credentials came from. It never holds secrets.
type Source struct {
	// Kind is one of: flag, access-token-env, service-account-json-env,
	// service-account-env, key-command-env, profile, application-default.
	Kind string `json:"source"`
	// Storage says where a profile keeps its key: file, keychain or command.
	Storage string `json:"storage,omitempty"`
	// Path is the key file path, when the source is a file.
	Path string `json:"path,omitempty"`
	// Profile is the profile name, when the source is a profile.
	Profile string `json:"profile,omitempty"`
	// Type is the credential type from the key file, e.g. service_account.
	Type string `json:"type,omitempty"`
	// ClientEmail is the service account email, when known.
	ClientEmail string `json:"client_email,omitempty"`
	// ProjectID is the Google Cloud project that owns the service account.
	ProjectID string `json:"project_id,omitempty"`
}

// Resolve finds credentials, most explicit source first:
//
//  1. --service-account flag
//  2. PLAYSHIP_ACCESS_TOKEN (a ready-made OAuth access token)
//  3. PLAYSHIP_SERVICE_ACCOUNT_JSON (key file content, raw or base64)
//  4. PLAYSHIP_SERVICE_ACCOUNT (key file path)
//  5. PLAYSHIP_SERVICE_ACCOUNT_COMMAND (a command that prints the key)
//  6. the active profile: its key file, keychain item or key command
//  7. Application Default Credentials (GOOGLE_APPLICATION_CREDENTIALS,
//     gcloud, workload identity federation, metadata server)
func Resolve(ctx context.Context, opts Options) (oauth2.TokenSource, Source, error) {
	if opts.FlagPath != "" {
		ts, src, err := fromFile(ctx, opts.FlagPath)
		src.Kind = "flag"
		return ts, src, err
	}
	if tok := strings.TrimSpace(os.Getenv(EnvAccessToken)); tok != "" {
		return oauth2.StaticTokenSource(&oauth2.Token{AccessToken: tok}), Source{Kind: "access-token-env"}, nil
	}
	if raw := strings.TrimSpace(os.Getenv(EnvServiceAccountJSON)); raw != "" {
		data, err := decodeInline(raw)
		if err != nil {
			return nil, Source{}, fmt.Errorf("%s: %w", EnvServiceAccountJSON, err)
		}
		ts, src, err := fromJSON(ctx, data)
		src.Kind = "service-account-json-env"
		return ts, src, err
	}
	if p := os.Getenv(EnvServiceAccountPath); p != "" {
		ts, src, err := fromFile(ctx, p)
		src.Kind = "service-account-env"
		return ts, src, err
	}
	if command := strings.TrimSpace(os.Getenv(EnvKeyCommand)); command != "" {
		ts, src, err := fromCommand(ctx, command)
		src.Kind = "key-command-env"
		if err != nil {
			return nil, src, fmt.Errorf("%s: %w", EnvKeyCommand, err)
		}
		return ts, src, nil
	}
	if ts, src, ok, err := fromProfile(ctx, opts); ok {
		return ts, src, err
	}
	creds, err := google.FindDefaultCredentials(tokenContext(ctx), scopes...)
	if err != nil {
		// If the user pointed at a credential file, say why it failed
		// instead of claiming there is nothing configured.
		if os.Getenv(envADC) != "" {
			return nil, Source{Kind: "application-default"}, fmt.Errorf("%s: %w", envADC, err)
		}
		return nil, Source{}, ErrNoCredentials
	}
	src := Source{Kind: "application-default", ProjectID: creds.ProjectID}
	if len(creds.JSON) > 0 {
		meta := inspect(creds.JSON)
		src.Type, src.ClientEmail = meta.Type, meta.ClientEmail
	}
	return creds.TokenSource, src, nil
}

// ResolveExplicit resolves only what opts names: the flag path, else the
// profile's own key source. It ignores the environment and Application
// Default Credentials, so `auth login` validates the key being saved and
// not whatever else happens to be configured.
func ResolveExplicit(ctx context.Context, opts Options) (oauth2.TokenSource, Source, error) {
	if opts.FlagPath != "" {
		ts, src, err := fromFile(ctx, opts.FlagPath)
		src.Kind = "flag"
		return ts, src, err
	}
	if ts, src, ok, err := fromProfile(ctx, opts); ok {
		return ts, src, err
	}
	return nil, Source{}, ErrNoCredentials
}

// fromProfile resolves the active profile's key source. ok is false when
// the profile has none.
func fromProfile(ctx context.Context, opts Options) (ts oauth2.TokenSource, src Source, ok bool, err error) {
	switch {
	case opts.ProfileKeychain:
		ts, src, err = fromKeychain(ctx, opts.Keychain, opts.ProfileName)
		src.Kind, src.Storage, src.Profile = "profile", "keychain", opts.ProfileName
		return ts, src, true, err
	case opts.ProfileCommand != "":
		ts, src, err = fromCommand(ctx, opts.ProfileCommand)
		src.Kind, src.Storage, src.Profile = "profile", "command", opts.ProfileName
		if err != nil {
			return nil, src, true, fmt.Errorf("profile %q: %w", opts.ProfileName, err)
		}
		return ts, src, true, nil
	case opts.ProfilePath != "":
		ts, src, err = fromFile(ctx, opts.ProfilePath)
		src.Kind, src.Storage, src.Profile = "profile", "file", opts.ProfileName
		return ts, src, true, err
	}
	return nil, Source{}, false, nil
}

func fromFile(ctx context.Context, path string) (oauth2.TokenSource, Source, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, Source{Path: path}, fmt.Errorf("read service account key: %w", err)
	}
	ts, src, err := fromJSON(ctx, data)
	src.Path = path
	if err != nil {
		return nil, src, fmt.Errorf("%s: %w", path, err)
	}
	return ts, src, nil
}

func fromKeychain(ctx context.Context, store keychain.Store, account string) (oauth2.TokenSource, Source, error) {
	if store == nil {
		return nil, Source{}, keychain.ErrUnsupported
	}
	data, err := store.Get(account)
	if errors.Is(err, keychain.ErrNotFound) {
		return nil, Source{}, fmt.Errorf("profile %q keeps its key in the keychain, but the item is missing; run `playship auth login --keychain` again", account)
	}
	if err != nil {
		return nil, Source{}, err
	}
	return fromJSON(ctx, data)
}

// keyCommandTimeout leaves room for a password manager to ask for a
// fingerprint or a passphrase.
const keyCommandTimeout = 2 * time.Minute

// fromCommand runs a shell command and reads key file content, as raw JSON
// or base64, from its standard output.
func fromCommand(ctx context.Context, command string) (oauth2.TokenSource, Source, error) {
	// The command's deadline ends when it returns. The token source
	// must keep the caller's context for later exchanges and refreshes.
	commandCtx, cancel := context.WithTimeout(ctx, keyCommandTimeout)
	defer cancel()
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.CommandContext(commandCtx, "cmd", "/C", command)
	} else {
		cmd = exec.CommandContext(commandCtx, "sh", "-c", command)
	}
	// A child can keep the shell's output pipes open after cancellation.
	// Bound the wait for those pipes so a stalled helper cannot hang CI.
	cmd.WaitDelay = time.Second
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		// Report the command's stderr, never its stdout: that is the key.
		detail := strings.TrimSpace(stderr.String())
		if line, _, _ := strings.Cut(detail, "\n"); line != "" {
			return nil, Source{}, fmt.Errorf("key command failed: %w: %s", err, line)
		}
		return nil, Source{}, fmt.Errorf("key command failed: %w", err)
	}
	raw := strings.TrimSpace(string(out))
	if raw == "" {
		return nil, Source{}, errors.New("key command printed nothing")
	}
	data, err := decodeInline(raw)
	if err != nil {
		return nil, Source{}, fmt.Errorf("key command output: %w", err)
	}
	ts, src, err := fromJSON(ctx, data)
	if err != nil {
		return nil, src, fmt.Errorf("key command output: %w", err)
	}
	return ts, src, nil
}

type keyMeta struct {
	Type        string `json:"type"`
	ClientEmail string `json:"client_email"`
	ProjectID   string `json:"project_id"`
}

func inspect(data []byte) keyMeta {
	var m keyMeta
	_ = json.Unmarshal(data, &m)
	return m
}

// Inspect reads the non-secret metadata of a credential file's content.
func Inspect(data []byte) (Source, error) {
	if !json.Valid(data) {
		return Source{}, errors.New("not a JSON credential file")
	}
	m := inspect(data)
	if m.Type == "" {
		return Source{}, errors.New(`credential file has no "type" field`)
	}
	return Source{Type: m.Type, ClientEmail: m.ClientEmail, ProjectID: m.ProjectID}, nil
}

func fromJSON(ctx context.Context, data []byte) (oauth2.TokenSource, Source, error) {
	src, err := Inspect(data)
	if err != nil {
		return nil, src, err
	}
	var credType google.CredentialsType
	switch src.Type {
	case "service_account":
		credType = google.ServiceAccount
	case "external_account":
		// Workload identity federation, e.g. GitHub Actions OIDC.
		credType = google.ExternalAccount
	case "authorized_user":
		credType = google.AuthorizedUser
	case "impersonated_service_account":
		credType = google.ImpersonatedServiceAccount
	default:
		return nil, src, fmt.Errorf("unsupported credential type %q (expected a service account key)", src.Type)
	}
	creds, err := google.CredentialsFromJSONWithType(tokenContext(ctx), data, credType, scopes...)
	if err != nil {
		return nil, src, fmt.Errorf("load credentials: %w", err)
	}
	return creds.TokenSource, src, nil
}

// The OAuth service-account exchange uses http.Client.PostForm, which
// creates a request without the calling context. Carry cancellation into
// those requests without changing the shared client or the Play client.
func tokenContext(ctx context.Context) context.Context {
	if ctx.Done() == nil {
		return ctx
	}
	client := *oauth2.NewClient(ctx, nil)
	base := client.Transport
	if base == nil {
		base = http.DefaultTransport
	}
	client.Transport = tokenTransport{ctx, base}
	return context.WithValue(ctx, oauth2.HTTPClient, &client)
}

type tokenTransport struct {
	ctx  context.Context
	base http.RoundTripper
}

func (tr tokenTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Context().Done() == nil {
		req = req.WithContext(tr.ctx)
	}
	return tr.base.RoundTrip(req)
}

// decodeInline accepts key file content either as raw JSON or base64.
func decodeInline(raw string) ([]byte, error) {
	if strings.HasPrefix(raw, "{") {
		return []byte(raw), nil
	}
	data, err := base64.StdEncoding.DecodeString(raw)
	if err != nil {
		return nil, errors.New("value is neither JSON nor base64-encoded JSON")
	}
	return data, nil
}
