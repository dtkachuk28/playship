package auth

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/dtkachuk28/playship/internal/keychain"
)

// testKey returns a syntactically valid service account key file. The key
// is generated for the test and never used to contact Google.
func testKey(t *testing.T, email string) []byte {
	t.Helper()
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(map[string]string{
		"type":         "service_account",
		"project_id":   "test-project",
		"client_email": email,
		"private_key":  string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})),
		"token_uri":    "https://oauth2.googleapis.com/token",
	})
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func writeKey(t *testing.T, email string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "key.json")
	if err := os.WriteFile(path, testKey(t, email), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func clearEnv(t *testing.T) {
	t.Helper()
	for _, name := range []string{EnvAccessToken, EnvServiceAccountJSON, EnvServiceAccountPath, EnvKeyCommand} {
		t.Setenv(name, "")
	}
}

func TestResolvePrecedence(t *testing.T) {
	flagKey := writeKey(t, "flag@example.iam.gserviceaccount.com")
	envKey := writeKey(t, "env@example.iam.gserviceaccount.com")
	profileKey := writeKey(t, "profile@example.iam.gserviceaccount.com")
	inline := testKey(t, "inline@example.iam.gserviceaccount.com")

	tests := []struct {
		name      string
		env       map[string]string
		opts      Options
		wantKind  string
		wantEmail string
	}{
		{
			name:     "flag beats everything",
			env:      map[string]string{EnvAccessToken: "tok", EnvServiceAccountJSON: string(inline), EnvServiceAccountPath: envKey},
			opts:     Options{FlagPath: flagKey, ProfilePath: profileKey},
			wantKind: "flag", wantEmail: "flag@example.iam.gserviceaccount.com",
		},
		{
			name:     "access token beats key sources",
			env:      map[string]string{EnvAccessToken: "tok", EnvServiceAccountJSON: string(inline), EnvServiceAccountPath: envKey},
			opts:     Options{ProfilePath: profileKey},
			wantKind: "access-token-env",
		},
		{
			name:     "inline JSON beats path",
			env:      map[string]string{EnvServiceAccountJSON: string(inline), EnvServiceAccountPath: envKey},
			opts:     Options{ProfilePath: profileKey},
			wantKind: "service-account-json-env", wantEmail: "inline@example.iam.gserviceaccount.com",
		},
		{
			name:     "inline JSON may be base64",
			env:      map[string]string{EnvServiceAccountJSON: base64.StdEncoding.EncodeToString(inline)},
			wantKind: "service-account-json-env", wantEmail: "inline@example.iam.gserviceaccount.com",
		},
		{
			name:     "env path beats profile",
			env:      map[string]string{EnvServiceAccountPath: envKey},
			opts:     Options{ProfilePath: profileKey},
			wantKind: "service-account-env", wantEmail: "env@example.iam.gserviceaccount.com",
		},
		{
			name:     "profile",
			opts:     Options{ProfilePath: profileKey, ProfileName: "work"},
			wantKind: "profile", wantEmail: "profile@example.iam.gserviceaccount.com",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clearEnv(t)
			for k, v := range tt.env {
				t.Setenv(k, v)
			}
			ts, src, err := Resolve(context.Background(), tt.opts)
			if err != nil {
				t.Fatal(err)
			}
			if ts == nil {
				t.Fatal("nil token source")
			}
			if src.Kind != tt.wantKind || src.ClientEmail != tt.wantEmail {
				t.Errorf("source = %+v, want kind %q email %q", src, tt.wantKind, tt.wantEmail)
			}
			if tt.wantKind == "profile" && src.Profile != "work" {
				t.Errorf("profile = %q", src.Profile)
			}
		})
	}
}

func TestResolveAccessTokenIsUsedVerbatim(t *testing.T) {
	clearEnv(t)
	t.Setenv(EnvAccessToken, "  test-access-token  ")
	ts, _, err := Resolve(context.Background(), Options{})
	if err != nil {
		t.Fatal(err)
	}
	tok, err := ts.Token()
	if err != nil || tok.AccessToken != "test-access-token" {
		t.Errorf("token = %+v, %v", tok, err)
	}
}

func TestResolveErrors(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	tests := []struct {
		name string
		path string
		want string
	}{
		{"missing file", filepath.Join(dir, "nope.json"), "read service account key"},
		{"not JSON", write("garbage.json", "this is not json"), "not a JSON credential file"},
		{"no type", write("notype.json", `{"client_email":"x"}`), `no "type" field`},
		{"unsupported type", write("other.json", `{"type":"gdch_service_account"}`), "unsupported credential type"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clearEnv(t)
			_, _, err := Resolve(context.Background(), Options{FlagPath: tt.path})
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("err = %v, want it to contain %q", err, tt.want)
			}
		})
	}

	t.Run("bad inline value", func(t *testing.T) {
		clearEnv(t)
		t.Setenv(EnvServiceAccountJSON, "not json and not base64!")
		_, _, err := Resolve(context.Background(), Options{})
		if err == nil || !strings.Contains(err.Error(), EnvServiceAccountJSON) {
			t.Errorf("err = %v", err)
		}
	})
}

// A credential file the user configured but that cannot be loaded must be
// reported as such, not as "no credentials found".
func TestResolveReportsBrokenApplicationDefaultCredentials(t *testing.T) {
	clearEnv(t)
	t.Setenv("GOOGLE_APPLICATION_CREDENTIALS", filepath.Join(t.TempDir(), "typo.json"))
	_, _, err := Resolve(context.Background(), Options{})
	if err == nil || errors.Is(err, ErrNoCredentials) || !strings.Contains(err.Error(), "GOOGLE_APPLICATION_CREDENTIALS") {
		t.Errorf("err = %v, want an error naming GOOGLE_APPLICATION_CREDENTIALS", err)
	}
}

func TestResolveKeychainProfile(t *testing.T) {
	clearEnv(t)
	store := keychain.NewMemory()
	if err := store.Set("work", testKey(t, "kc@example.iam.gserviceaccount.com")); err != nil {
		t.Fatal(err)
	}

	_, src, err := Resolve(context.Background(), Options{ProfileKeychain: true, ProfileName: "work", Keychain: store})
	if err != nil {
		t.Fatal(err)
	}
	if src.Kind != "profile" || src.Storage != "keychain" || src.Profile != "work" || src.ClientEmail != "kc@example.iam.gserviceaccount.com" {
		t.Errorf("source = %+v", src)
	}

	_, _, err = Resolve(context.Background(), Options{ProfileKeychain: true, ProfileName: "gone", Keychain: store})
	if err == nil || !strings.Contains(err.Error(), "item is missing") {
		t.Errorf("missing item: err = %v", err)
	}
	_, _, err = Resolve(context.Background(), Options{ProfileKeychain: true, ProfileName: "work"})
	if !errors.Is(err, keychain.ErrUnsupported) {
		t.Errorf("no store: err = %v, want ErrUnsupported", err)
	}
}

func TestResolveKeyCommand(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the test commands are written for a POSIX shell")
	}
	envKey := writeKey(t, "env-command@example.iam.gserviceaccount.com")
	profileKey := writeKey(t, "profile-command@example.iam.gserviceaccount.com")
	pathKey := writeKey(t, "path@example.iam.gserviceaccount.com")

	t.Run("profile command", func(t *testing.T) {
		clearEnv(t)
		_, src, err := Resolve(context.Background(), Options{ProfileCommand: "cat '" + profileKey + "'", ProfileName: "p"})
		if err != nil || src.Storage != "command" || src.ClientEmail != "profile-command@example.iam.gserviceaccount.com" {
			t.Errorf("source = %+v, err %v", src, err)
		}
	})
	t.Run("output may be base64", func(t *testing.T) {
		clearEnv(t)
		_, src, err := Resolve(context.Background(), Options{ProfileCommand: "base64 < '" + profileKey + "' | tr -d '\\n'", ProfileName: "p"})
		if err != nil || src.ClientEmail != "profile-command@example.iam.gserviceaccount.com" {
			t.Errorf("source = %+v, err %v", src, err)
		}
	})
	t.Run("environment command beats the profile, a key path beats both", func(t *testing.T) {
		clearEnv(t)
		t.Setenv(EnvKeyCommand, "cat '"+envKey+"'")
		opts := Options{ProfileCommand: "cat '" + profileKey + "'", ProfileName: "p"}
		_, src, err := Resolve(context.Background(), opts)
		if err != nil || src.Kind != "key-command-env" || src.ClientEmail != "env-command@example.iam.gserviceaccount.com" {
			t.Errorf("source = %+v, err %v", src, err)
		}
		t.Setenv(EnvServiceAccountPath, pathKey)
		_, src, err = Resolve(context.Background(), opts)
		if err != nil || src.Kind != "service-account-env" {
			t.Errorf("source = %+v, err %v", src, err)
		}
	})
	t.Run("a failing command reports its stderr and never its stdout", func(t *testing.T) {
		clearEnv(t)
		_, _, err := Resolve(context.Background(), Options{ProfileCommand: "echo SECRET-ON-STDOUT; echo vault is locked >&2; exit 3", ProfileName: "p"})
		if err == nil || !strings.Contains(err.Error(), "vault is locked") || strings.Contains(err.Error(), "SECRET-ON-STDOUT") {
			t.Errorf("err = %v", err)
		}
	})
	t.Run("output that is not a key", func(t *testing.T) {
		clearEnv(t)
		for _, command := range []string{"true", "echo hello"} {
			_, _, err := Resolve(context.Background(), Options{ProfileCommand: command, ProfileName: "p"})
			if err == nil || strings.Contains(err.Error(), "hello") {
				t.Errorf("%q: err = %v", command, err)
			}
		}
	})
}

// `auth login` must validate the key being saved, not whatever else is set
// in the environment.
func TestResolveExplicitIgnoresTheEnvironment(t *testing.T) {
	clearEnv(t)
	t.Setenv(EnvAccessToken, "token-from-environment")
	key := writeKey(t, "explicit@example.iam.gserviceaccount.com")

	_, src, err := ResolveExplicit(context.Background(), Options{FlagPath: key})
	if err != nil || src.Kind != "flag" || src.ClientEmail != "explicit@example.iam.gserviceaccount.com" {
		t.Errorf("source = %+v, err %v", src, err)
	}
	if _, _, err := ResolveExplicit(context.Background(), Options{}); !errors.Is(err, ErrNoCredentials) {
		t.Errorf("nothing named: err = %v, want ErrNoCredentials", err)
	}
}
