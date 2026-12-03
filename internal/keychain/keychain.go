// Package keychain stores service account keys in the operating system's
// credential store, so they do not have to live in a file on disk.
//
// Three stores are supported, each through an interface that needs no cgo,
// so playship stays one static binary:
//
//   - macOS: the login Keychain, through /usr/bin/security
//   - Windows: Credential Manager, through the Win32 credential functions
//   - Linux: the Secret Service (GNOME Keyring, KWallet), through
//     secret-tool
//
// Where there is no store, or it cannot be reached (a server, a container),
// the methods fail with ErrUnsupported; use a key command instead (see
// "playship auth login --key-command").
package keychain

import (
	"errors"
	"fmt"
	"regexp"
	"sync"
)

// Service is the name every playship item is filed under.
const Service = "playship"

var (
	// ErrUnsupported means there is no credential store to use: the
	// platform has none that playship supports, or it is not available
	// here.
	ErrUnsupported = errors.New("the system keychain is not available")
	// ErrNotFound means there is no item for the account.
	ErrNotFound = errors.New("no such keychain item")
)

// Store keeps one secret per account. playship uses the profile name as the
// account.
type Store interface {
	// Set creates or replaces the secret for account.
	Set(account string, secret []byte) error
	// Get returns the secret for account, or ErrNotFound.
	Get(account string) ([]byte, error)
	// Delete removes the secret for account, or returns ErrNotFound.
	Delete(account string) error
}

// account names become arguments to system tools, so they are restricted to
// characters that need no quoting anywhere.
var accountPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// CheckAccount reports whether name can be used as an account.
func CheckAccount(name string) error {
	if !accountPattern.MatchString(name) {
		return fmt.Errorf("profile name %q cannot be used with the keychain: use letters, digits, '.', '_' and '-' only", name)
	}
	return nil
}

// Memory is an in-memory Store for tests.
type Memory struct {
	mu    sync.Mutex
	items map[string][]byte
}

// NewMemory returns an empty in-memory store.
func NewMemory() *Memory { return &Memory{items: map[string][]byte{}} }

// Set implements Store.
func (m *Memory) Set(account string, secret []byte) error {
	if err := CheckAccount(account); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.items[account] = append([]byte(nil), secret...)
	return nil
}

// Get implements Store.
func (m *Memory) Get(account string) ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	secret, ok := m.items[account]
	if !ok {
		return nil, ErrNotFound
	}
	return append([]byte(nil), secret...), nil
}

// Delete implements Store.
func (m *Memory) Delete(account string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.items[account]; !ok {
		return ErrNotFound
	}
	delete(m.items, account)
	return nil
}

// Accounts returns how many items are stored.
func (m *Memory) Accounts() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.items)
}

type unsupported struct{}

func (unsupported) Set(string, []byte) error   { return ErrUnsupported }
func (unsupported) Get(string) ([]byte, error) { return nil, ErrUnsupported }
func (unsupported) Delete(string) error        { return ErrUnsupported }
