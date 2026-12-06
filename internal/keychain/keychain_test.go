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

// Windows and macOS limit how much one item holds, so larger secrets are
// split. The limit here is the real one of Windows.
func TestSplitStore(t *testing.T) {
	items := &memoryItems{limit: 2560, items: map[string][]byte{}}
	s := splitStore{items: items}
	exercise(t, s, "default")
	if len(items.items) != 0 {
		t.Errorf("items left behind: %d", len(items.items))
	}

	for _, size := range []int{0, 1, partSize - 1, partSize, partSize + 1, 2 * partSize, 3*partSize + 17} {
		secret := bytes.Repeat([]byte("k"), size)
		if err := s.Set("default", secret); err != nil {
			t.Fatalf("%d bytes: %v", size, err)
		}
		got, err := s.Get("default")
		if err != nil || !bytes.Equal(got, secret) {
			t.Fatalf("%d bytes: got %d, err %v", size, len(got), err)
		}
		wantItems := 1
		if size > partSize {
			wantItems = 1 + (size+partSize-1)/partSize
		}
		if len(items.items) != wantItems {
			t.Errorf("%d bytes: stored in %d items, want %d", size, len(items.items), wantItems)
		}
	}

	// A shorter secret after a longer one leaves no parts behind.
	if err := s.Set("default", []byte("short")); err != nil {
		t.Fatal(err)
	}
	if len(items.items) != 1 || string(items.items["default"]) != "short" {
		t.Errorf("after a shorter secret: %d items", len(items.items))
	}

	// An item written by an earlier version, whole under the account's
	// name, is still read.
	items.items["old"] = []byte(`{"type":"service_account"}`)
	if got, err := s.Get("old"); err != nil || string(got) != `{"type":"service_account"}` {
		t.Errorf("legacy item: %q, %v", got, err)
	}

	// A secret that looks like the marker survives.
	tricky := []byte(partsMarker + "2")
	if err := s.Set("default", tricky); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Get("default"); err != nil || !bytes.Equal(got, tricky) {
		t.Errorf("marker-like secret: %q, %v", got, err)
	}

	// A missing part is an error, never a shorter secret.
	if err := s.Set("default", bytes.Repeat([]byte("k"), 3*partSize)); err != nil {
		t.Fatal(err)
	}
	delete(items.items, "default/2")
	if _, err := s.Get("default"); err == nil {
		t.Error("a missing part went unnoticed")
	}
	// Deleting still clears what is left.
	if err := s.Delete("default"); err != nil {
		t.Fatal(err)
	}
	delete(items.items, "old")
	if len(items.items) != 0 {
		t.Errorf("items left after Delete: %v", len(items.items))
	}

	// Two profiles whose names differ only by a suffix do not collide: a
	// part's name contains a slash, which no account name may.
	if err := CheckAccount("default/1"); err == nil {
		t.Error("a part name is accepted as an account name")
	}
}

// failingItems fails every write after the first few.
type failingItems struct {
	*memoryItems
	writesLeft int
}

func (f *failingItems) setItem(name string, secret []byte) error {
	if f.writesLeft == 0 {
		return errors.New("keychain is locked")
	}
	f.writesLeft--
	return f.memoryItems.setItem(name, secret)
}

// A write that fails part way leaves no pieces of the key in the keychain,
// and a key too large to store does not remove the one that is there.
func TestSplitStoreFailedSet(t *testing.T) {
	for writes := 0; writes <= 3; writes++ {
		items := &failingItems{memoryItems: &memoryItems{limit: 2560, items: map[string][]byte{}}, writesLeft: writes}
		s := splitStore{items: items}
		if err := s.Set("default", bytes.Repeat([]byte("k"), 3*partSize)); err == nil {
			t.Fatalf("%d writes: Set succeeded", writes)
		}
		if len(items.items) != 0 {
			t.Errorf("%d writes allowed: items left behind: %d", writes, len(items.items))
		}
	}

	items := &memoryItems{limit: 2560, items: map[string][]byte{}}
	s := splitStore{items: items}
	if err := s.Set("default", []byte("old key")); err != nil {
		t.Fatal(err)
	}
	if err := s.Set("default", bytes.Repeat([]byte("k"), (maxParts+1)*partSize)); err == nil {
		t.Fatal("an oversized key was accepted")
	}
	if got, err := s.Get("default"); err != nil || string(got) != "old key" {
		t.Errorf("after an oversized key: %q, %v", got, err)
	}
}

// The real keychain is only touched on request: it belongs to the person
// running the tests. Run with PLAYSHIP_TEST_KEYCHAIN=1 on macOS, Windows,
// or a Linux session with a Secret Service. CI does, on all three.
func TestSystemStore(t *testing.T) {
	switch runtime.GOOS {
	case "darwin", "linux", "windows":
	default:
		if err := System().Set("default", []byte("x")); !errors.Is(err, ErrUnsupported) {
			t.Errorf("Set on %s: err = %v, want ErrUnsupported", runtime.GOOS, err)
		}
		return
	}
	if os.Getenv("PLAYSHIP_TEST_KEYCHAIN") == "" {
		t.Skip("set PLAYSHIP_TEST_KEYCHAIN=1 to test against the real system keychain")
	}
	s := System()
	exercise(t, s, "playship-selftest")

	// A real key is larger than one Windows credential can hold; a long
	// secret must come back whole, and a shorter one written after it must
	// not keep its tail.
	long := bytes.Repeat([]byte("0123456789abcdef"), 400) // 6400 bytes
	if err := s.Set("playship-selftest", long); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Get("playship-selftest"); err != nil || !bytes.Equal(got, long) {
		t.Fatalf("long secret: got %d bytes, err %v; want %d", len(got), err, len(long))
	}
	if err := s.Set("playship-selftest", []byte("short")); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Get("playship-selftest"); err != nil || string(got) != "short" {
		t.Errorf("after a shorter secret: %q, %v", got, err)
	}
	if err := s.Delete("playship-selftest"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get("playship-selftest"); !errors.Is(err, ErrNotFound) {
		t.Errorf("after Delete: err = %v, want ErrNotFound", err)
	}
}
