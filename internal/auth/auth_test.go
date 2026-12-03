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
	"strings"
	"testing"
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
	for _, name := range []string{EnvAccessToken, EnvServiceAccountJSON, EnvServiceAccountPath} {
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
