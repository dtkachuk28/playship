//go:build linux

package keychain

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// secretTool is libsecret's command-line client for the Secret Service,
// the D-Bus interface that GNOME Keyring and KWallet implement. Using it
// keeps playship a static binary with no D-Bus library of its own.
const secretTool = "secret-tool"

// An unlock prompt may be waiting for the user, so allow more time than a
// plain lookup needs.
const commandTimeout = 2 * time.Minute

// System returns the user's Secret Service collection.
//
// Items are encrypted at rest and locked with the keyring. While it is
// unlocked, any program running as the same user can read them, as with
// the macOS Keychain.
//
// A large secret is split over several items, as on the other systems:
// secret-tool was seen to store a long secret incompletely.
func System() Store { return splitStore{items: secretService{service: Service}} }

type secretService struct{ service string }

func (s secretService) attributes(account string) []string {
	return []string{"service", s.service, "account", account}
}

func (s secretService) setItem(account string, secret []byte) error {
	// The secret goes in on standard input, never as an argument, so it
	// does not appear in the process list. It is base64-encoded so that
	// it is a single line whatever bytes it holds.
	args := append([]string{"store", "--label=playship: " + account}, s.attributes(account)...)
	if _, err := s.run([]byte(base64.StdEncoding.EncodeToString(secret)), args...); err != nil {
		return fmt.Errorf("store key in the keyring: %w", err)
	}
	got, err := s.getItem(account)
	if err != nil {
		return fmt.Errorf("store key in the keyring: %w", err)
	}
	if !bytes.Equal(got, secret) {
		return errors.New("store key in the keyring: the stored item does not match what was written")
	}
	return nil
}

func (s secretService) getItem(account string) ([]byte, error) {
	out, err := s.run(nil, append([]string{"lookup"}, s.attributes(account)...)...)
	if err != nil {
		return nil, err
	}
	secret, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(out)))
	if err != nil {
		return nil, errors.New("keyring item is not in the format playship writes")
	}
	return secret, nil
}

func (s secretService) deleteItem(account string) error {
	// secret-tool clear succeeds whether or not anything matched, so look
	// first to be able to say that there was nothing to delete.
	if _, err := s.getItem(account); err != nil {
		return err
	}
	_, err := s.run(nil, append([]string{"clear"}, s.attributes(account)...)...)
	return err
}

// run executes secret-tool. Its standard output is never included in
// errors: for lookup it is the secret. Its standard error is a diagnostic
// and is safe to show.
func (s secretService) run(stdin []byte, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, secretTool, args...)
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err == nil {
		return out, nil
	}
	if errors.Is(err, exec.ErrNotFound) {
		return nil, fmt.Errorf("%w: secret-tool was not found; install it (package libsecret-tools on Debian and Ubuntu, libsecret on Fedora and Arch)", ErrUnsupported)
	}
	diagnostic := strings.TrimSpace(stderr.String())
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) && args[0] == "lookup" && diagnostic == "" {
		// A lookup that matches nothing exits with a failure and says
		// nothing.
		return nil, ErrNotFound
	}
	if diagnostic == "" {
		diagnostic = err.Error()
	}
	return nil, fmt.Errorf("%w: secret-tool %s failed: %s. It needs a running Secret Service, such as GNOME Keyring or KWallet, which a server or a container usually does not have", ErrUnsupported, args[0], diagnostic)
}
