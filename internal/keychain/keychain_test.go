package keychain

import (
	"bytes"
	"errors"
	"os"
	"runtime"
	"testing"
)

func TestCheckAccount(t *testing.T) {
	for _, ok := range []string{"default", "client-a", "work_2", "a.b", "A1"} {
		if err := CheckAccount(ok); err != nil {
			t.Errorf("CheckAccount(%q) = %v, want nil", ok, err)
		}
	}
	// Anything that could be read as a separate argument or an option.
	for _, bad := range []string{"", "two words", "-flag", "a;b", "a\nb", `a"b`, "a/b", "é"} {
		if err := CheckAccount(bad); err == nil {
			t.Errorf("CheckAccount(%q) = nil, want an error", bad)
		}
	}
}

// exercise runs the Store contract against any implementation.
func exercise(t *testing.T, s Store, account string) {
	t.Helper()
	if _, err := s.Get(account); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Get before Set: err = %v, want ErrNotFound", err)
	}
	// About the size of a real service account key, with bytes that would
	// need quoting if they were passed as text.
	secret := bytes.Repeat([]byte("{\"k\": \"line\\n -w 'x' $(y)\"}\n"), 90)
	if err := s.Set(account, secret); err != nil {
		t.Fatal(err)
	}
	got, err := s.Get(account)
	if err != nil || !bytes.Equal(got, secret) {
		t.Fatalf("Get after Set: %d bytes, err %v; want the %d bytes written", len(got), err, len(secret))
	}
	if err := s.Set(account, []byte("replaced")); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Get(account); string(got) != "replaced" {
		t.Errorf("Set did not replace the item: %q", got)
	}
	if err := s.Delete(account); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(account); !errors.Is(err, ErrNotFound) {
		t.Errorf("second Delete: err = %v, want ErrNotFound", err)
	}
	if err := s.Set("bad name", secret); err == nil {
		t.Error("Set accepted an account name with a space")
	}
}

func TestMemoryStore(t *testing.T) {
	exercise(t, NewMemory(), "default")
}

// The real keychain is only touched on request: it belongs to the person
// running the tests. Run with PLAYSHIP_TEST_KEYCHAIN=1 on macOS.
func TestSystemStore(t *testing.T) {
	if runtime.GOOS != "darwin" {
		if err := System().Set("default", []byte("x")); !errors.Is(err, ErrUnsupported) {
			t.Errorf("Set on %s: err = %v, want ErrUnsupported", runtime.GOOS, err)
		}
		return
	}
	if os.Getenv("PLAYSHIP_TEST_KEYCHAIN") == "" {
		t.Skip("set PLAYSHIP_TEST_KEYCHAIN=1 to test against the real login keychain")
	}
	exercise(t, System(), "playship-selftest")
}
