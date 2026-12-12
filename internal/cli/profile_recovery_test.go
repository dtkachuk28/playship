package cli

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/dtkachuk28/playship/internal/keychain"
)

func TestConflictingProfileFlagsLeaveConfigAlone(t *testing.T) {
	f, srv := newFakePlay(t)
	const saved = `{"default_profile":"personal","profiles":{"personal":{"policy":"read-only"},"work":{}}}`
	for _, args := range [][]string{
		{"auth", "logout", "--profile", "work"},
		{"auth", "logout", "--all", "--name", "work"},
		{"auth", "logout", "--all", "--profile", "work"},
		{"auth", "login", "--profile", "work", "--key-command", "exit 1", "--skip-validation"},
		{"auth", "update", "--profile", "work", "--name", "personal", "--package", testPkg},
		{"auth", "use", "--profile", "personal", "--name", "work"},
	} {
		s := newSession(t, srv)
		s.cfg = writeFile(t, "config.json", saved)
		if res := s.run(args...); res.code != ExitUsage || !strings.Contains(res.stderr, "--name") {
			t.Errorf("%v: exit %d, stderr %q", args, res.code, res.stderr)
		}
		if data, err := os.ReadFile(s.cfg); err != nil || string(data) != saved {
			t.Errorf("%v changed the config", args)
		}
	}
	f.assertCalls()
}

func TestLoginDoesNotOverwriteConcurrentPolicyChange(t *testing.T) {
	f, _ := newFakePlay(t)
	path := writeFile(t, "config.json", `{"profiles":{"ci":{"policy":"dry-run"}}}`)
	const tightened = `{"profiles":{"ci":{"policy":"read-only"},"other":{}}}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := os.WriteFile(path, []byte(tightened), 0o600); err != nil {
			t.Error(err)
		}
		f.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	s := newSession(t, srv)
	s.cfg = path
	res := s.run("auth", "login", "--name", "ci", "--service-account", writeServiceAccountKey(t, srv), "--keychain")
	if res.code != ExitError || !strings.Contains(res.stderr, "config changed") {
		t.Errorf("expected a config conflict, exit %d", res.code)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != tightened {
		t.Error("newer policy or unrelated profile lost")
	}
	if _, err := s.kc.Get("ci"); !errors.Is(err, keychain.ErrNotFound) {
		t.Error("conflicting login left a key behind")
	}
	f.assertCalls("POST /token")
}

func TestCredentialRotationRetainsPolicy(t *testing.T) {
	f, srv := newFakePlay(t)
	s := newSession(t, srv)
	s.cfg = writeFile(t, "config.json", `{"default_profile":"ci","profiles":{"ci":{"policy":"read-only"}}}`)
	login := []string{"auth", "login", "--name", "ci", "--key-command", "exit 1", "--skip-validation"}
	if res := s.run(login...); res.code != ExitOK || !strings.Contains(res.stdout, `"policy":"read-only"`) {
		t.Fatalf("policy after replacement: %+v", res)
	}
	if res := s.run("auth", "list"); res.code != ExitOK || !strings.Contains(res.stdout, `"policy":"read-only"`) {
		t.Errorf("saved policy after replacement: %+v", res)
	}
	if res := s.run(append(login, "--policy", "full")...); res.code != ExitOK || !strings.Contains(res.stdout, `"policy":"full"`) {
		t.Errorf("explicit policy change: %+v", res)
	}
	f.assertCalls()
}

// Simulate a store whose replacement fails after deleting the old item.
type interruptedKeychain struct {
	*keychain.Memory
	writes      int
	failRestore bool
}

func (s *interruptedKeychain) Set(name string, key []byte) error {
	s.writes++
	if s.writes == 1 {
		if err := s.Delete(name); err != nil {
			return err
		}
		return errors.New("interrupted keychain write")
	}
	if s.failRestore {
		return errors.New("private-backend-value")
	}
	return s.Memory.Set(name, key)
}

func TestKeychainLoginSkipsUnchangedKey(t *testing.T) {
	f, srv := newFakePlay(t)
	s := newSession(t, srv)
	store := &interruptedKeychain{Memory: keychain.NewMemory()}
	s.kc = store
	const key = `{"type":"service_account"}`
	if err := store.Memory.Set("default", []byte(key)); err != nil {
		t.Fatal(err)
	}
	res := s.run("auth", "login", "--service-account", writeFile(t, "key.json", key), "--keychain", "--skip-validation", "--policy", "read-only")
	if res.code != ExitOK || store.writes != 0 {
		t.Fatalf("same key login exited %d with %d keychain writes", res.code, store.writes)
	}
	if list := s.run("auth", "list"); list.code != ExitOK || !strings.Contains(list.stdout, `"policy":"read-only"`) {
		t.Error("profile settings were not saved")
	}
	f.assertCalls()
}

func TestKeychainRestoreFailureIsReported(t *testing.T) {
	f, srv := newFakePlay(t)
	s := newSession(t, srv)
	store := &interruptedKeychain{Memory: keychain.NewMemory(), failRestore: true}
	s.kc = store
	if err := store.Memory.Set("default", []byte("original-value")); err != nil {
		t.Fatal(err)
	}
	s.cfg = writeFile(t, "config.json", `{"default_profile":"default","profiles":{"default":{"keychain":true}}}`)
	key := writeFile(t, "key.json", `{"type":"service_account","project_id":"replacement-value"}`)
	res := s.run("auth", "login", "--service-account", key, "--keychain", "--skip-validation")
	if res.code != ExitError || !strings.Contains(res.stderr, "could not restore the previous keychain item") ||
		!strings.Contains(res.stderr, "interrupted keychain write") || strings.Contains(res.stdout+res.stderr, "-value") {
		t.Error("expected both failures without key material or raw backend details")
	}
	f.assertCalls()
}

func TestInterruptedKeychainReplacement(t *testing.T) {
	f, srv := newFakePlay(t)
	s := newSession(t, srv)
	store := &interruptedKeychain{Memory: keychain.NewMemory()}
	s.kc = store
	if err := store.Memory.Set("default", []byte("original-value")); err != nil {
		t.Fatal(err)
	}
	const saved = `{"default_profile":"default","profiles":{"default":{"keychain":true}}}`
	s.cfg = writeFile(t, "config.json", saved)
	key := writeFile(t, "key.json", `{"type":"service_account","project_id":"replacement-value"}`)
	res := s.run("auth", "login", "--service-account", key, "--keychain", "--skip-validation")
	if res.code == ExitOK || !strings.Contains(res.stderr, "interrupted keychain write") || strings.Contains(res.stdout+res.stderr, "-value") {
		t.Error("expected the keychain failure without key material")
	}
	if got, err := store.Get("default"); err != nil || string(got) != "original-value" {
		t.Error("original key lost")
	}
	if data, err := os.ReadFile(s.cfg); err != nil || string(data) != saved {
		t.Error("config changed despite failed keychain write")
	}
	f.assertCalls()
}

func TestFailedProfileSavePreservesKeys(t *testing.T) {
	const saved = `{"default_profile":"default","profiles":{"default":{"keychain":true},"work":{"keychain":true}}}`
	key := writeFile(t, "key.json", `{"type":"service_account","project_id":"replacement-value"}`)
	for name, args := range map[string][]string{
		"logout":         {"auth", "logout"},
		"logout all":     {"auth", "logout", "--all"},
		"switch to file": {"auth", "login", "--service-account", key, "--skip-validation"},
		"replace key":    {"auth", "login", "--service-account", key, "--skip-validation", "--keychain"},
		"new key":        {"auth", "login", "--service-account", key, "--skip-validation", "--keychain", "--name", "new"},
	} {
		t.Run(name, func(t *testing.T) {
			f, srv := newFakePlay(t)
			s := newSession(t, srv)
			s.cfg = writeFile(t, "config.json", saved)
			if err := os.Chmod(s.cfg, 0o400); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(s.cfg, 0o600) })
			for _, profile := range []string{"default", "work"} {
				if err := s.kc.Set(profile, []byte("original-"+profile)); err != nil {
					t.Fatal(err)
				}
			}
			res := s.run(args...)
			if res.code != ExitError || !strings.Contains(res.stderr, "read-only") {
				t.Fatalf("expected read-only config failure, exit %d", res.code)
			}
			if data, err := os.ReadFile(s.cfg); err != nil || string(data) != saved {
				t.Error("original config was changed")
			}
			for _, profile := range []string{"default", "work"} {
				if got, err := s.kc.Get(profile); err != nil || string(got) != "original-"+profile {
					t.Errorf("lost original key for %s", profile)
				}
			}
			if _, err := s.kc.Get("new"); !errors.Is(err, keychain.ErrNotFound) {
				t.Error("failed login left a new key behind")
			}
			if strings.Contains(res.stdout+res.stderr, "original-") || strings.Contains(res.stdout+res.stderr, "replacement-value") {
				t.Error("output exposed key material")
			}
			f.assertCalls()
		})
	}
}
