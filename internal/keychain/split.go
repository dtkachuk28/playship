package keychain

import (
	"bytes"
	"errors"
	"fmt"
	"strconv"
)

// itemStore is a credential store that holds one small secret per name.
// Names are an account, or an account followed by a slash and a part
// number.
type itemStore interface {
	setItem(name string, secret []byte) error
	// getItem returns ErrNotFound when there is no such item.
	getItem(name string) ([]byte, error)
	// deleteItem returns ErrNotFound when there is no such item.
	deleteItem(name string) error
}

// Stores limit how much one item can hold: Windows allows 2560 bytes per
// credential, the macOS security tool reads a command line of about 4096
// characters, which fits roughly 3000 bytes once encoded, and secret-tool
// on Linux was seen to store a 6400-byte secret incompletely. A service
// account key is close to the first two limits, and other credential files
// are larger, so a secret that does not fit in one item is split over
// several.
const (
	// partSize is how much of a secret one item holds.
	partSize = 2048
	// maxParts bounds how much is read back, whatever the stored count says.
	maxParts = 64
	// partsMarker starts the content of an item that only says how many
	// parts hold the secret.
	partsMarker = "playship-parts:"
)

// splitStore stores secrets of any size in an itemStore.
//
// A secret that fits is stored in one item under the account's name, which
// is also how earlier versions stored every secret. A larger one is stored
// as parts, with the account's item holding the marker and their number:
//
//	default      "playship-parts:2"
//	default/1    first 2048 bytes
//	default/2    the rest
type splitStore struct{ items itemStore }

func partName(account string, n int) string { return account + "/" + strconv.Itoa(n) }

// parts reads how many parts an account's head item announces: 0 when the
// item holds the secret itself.
func parts(head []byte) (int, error) {
	if !bytes.HasPrefix(head, []byte(partsMarker)) {
		return 0, nil
	}
	n, err := strconv.Atoi(string(head[len(partsMarker):]))
	if err != nil || n < 1 || n > maxParts {
		return 0, errors.New("keychain item is not in the format playship writes")
	}
	return n, nil
}

func (s splitStore) Set(account string, secret []byte) error {
	if err := CheckAccount(account); err != nil {
		return err
	}
	// A secret that looks like the marker is stored in parts too, so that
	// it can never be mistaken for one.
	whole := len(secret) <= partSize && !bytes.HasPrefix(secret, []byte(partsMarker))
	n := max(1, (len(secret)+partSize-1)/partSize)
	// Refuse a secret that cannot be stored before removing anything.
	if !whole && n > maxParts {
		return fmt.Errorf("the key is too large for the keychain (%d bytes)", len(secret))
	}
	// Remove what is there first, so that a shorter secret does not leave
	// parts of a longer one behind.
	if err := s.Delete(account); err != nil && !errors.Is(err, ErrNotFound) {
		return err
	}
	if whole {
		return s.items.setItem(account, secret)
	}
	for i := 1; i <= n; i++ {
		start := (i - 1) * partSize
		if err := s.items.setItem(partName(account, i), secret[start:min(start+partSize, len(secret))]); err != nil {
			s.removeParts(account, i)
			return err
		}
	}
	if err := s.items.setItem(account, []byte(partsMarker+strconv.Itoa(n))); err != nil {
		s.removeParts(account, n)
		return err
	}
	return nil
}

// removeParts deletes parts 1 to n of an account, as far as it can. It
// cleans up after a failed Set: without a head item that counts them, the
// parts written so far could not be found again, and would stay in the
// keychain holding pieces of the key.
func (s splitStore) removeParts(account string, n int) {
	for i := 1; i <= n; i++ {
		_ = s.items.deleteItem(partName(account, i))
	}
}

func (s splitStore) Get(account string) ([]byte, error) {
	if err := CheckAccount(account); err != nil {
		return nil, err
	}
	head, err := s.items.getItem(account)
	if err != nil {
		return nil, err
	}
	n, err := parts(head)
	if err != nil || n == 0 {
		return head, err
	}
	var secret []byte
	for i := 1; i <= n; i++ {
		part, err := s.items.getItem(partName(account, i))
		if err != nil {
			return nil, fmt.Errorf("read key from the keychain: part %d of %d: %w", i, n, err)
		}
		secret = append(secret, part...)
	}
	return secret, nil
}

func (s splitStore) Delete(account string) error {
	if err := CheckAccount(account); err != nil {
		return err
	}
	head, err := s.items.getItem(account)
	if err != nil {
		return err
	}
	// A head that cannot be read as a count is still deleted.
	n, _ := parts(head)
	for i := 1; i <= n; i++ {
		if err := s.items.deleteItem(partName(account, i)); err != nil && !errors.Is(err, ErrNotFound) {
			return err
		}
	}
	return s.items.deleteItem(account)
}

// memoryItems is an in-memory itemStore with a size limit, for tests.
type memoryItems struct {
	limit int
	items map[string][]byte
}

func (m *memoryItems) setItem(name string, secret []byte) error {
	if len(secret) > m.limit {
		return fmt.Errorf("item %s is %d bytes, over the limit of %d", name, len(secret), m.limit)
	}
	m.items[name] = append([]byte(nil), secret...)
	return nil
}

func (m *memoryItems) getItem(name string) ([]byte, error) {
	secret, ok := m.items[name]
	if !ok {
		return nil, ErrNotFound
	}
	return append([]byte(nil), secret...), nil
}

func (m *memoryItems) deleteItem(name string) error {
	if _, ok := m.items[name]; !ok {
		return ErrNotFound
	}
	delete(m.items, name)
	return nil
}
