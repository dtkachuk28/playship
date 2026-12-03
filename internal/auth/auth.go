// Package auth resolves Google credentials for the Play Developer API.
package auth

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"
)

// Scope is the only OAuth scope the Play Developer API defines.
const Scope = "https://www.googleapis.com/auth/androidpublisher"

// Environment variables consulted by Resolve.
const (
	EnvAccessToken        = "PLAYSHIP_ACCESS_TOKEN"
	EnvServiceAccountJSON = "PLAYSHIP_SERVICE_ACCOUNT_JSON"
	EnvServiceAccountPath = "PLAYSHIP_SERVICE_ACCOUNT"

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
	// ProfileName is the active profile's name, for reporting only.
	ProfileName string
}

// Source describes where credentials came from. It never holds secrets.
type Source struct {
	// Kind is one of: flag, access-token-env, service-account-json-env,
	// service-account-env, profile, application-default.
	Kind string `json:"source"`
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
//  5. the active profile's key file
//  6. Application Default Credentials (GOOGLE_APPLICATION_CREDENTIALS,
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
	if opts.ProfilePath != "" {
		ts, src, err := fromFile(ctx, opts.ProfilePath)
		src.Kind = "profile"
		src.Profile = opts.ProfileName
		return ts, src, err
	}
	creds, err := google.FindDefaultCredentials(ctx, Scope)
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
	creds, err := google.CredentialsFromJSONWithType(ctx, data, credType, Scope)
	if err != nil {
		return nil, src, fmt.Errorf("load credentials: %w", err)
	}
	return creds.TokenSource, src, nil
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
