//go:build darwin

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

// securityTool is macOS's command-line interface to the Keychain. Using it
// keeps playship a static binary: the native Keychain API needs cgo.
const securityTool = "/usr/bin/security"

// errSecItemNotFound is the exit status of the security tool when an item
// does not exist.
const errSecItemNotFound = 44

const commandTimeout = 30 * time.Second

// System returns the login keychain of the current user.
//
// Items are created by, and readable by, /usr/bin/security. They are
// encrypted at rest and locked with the keychain, but any program running
// as the same user can ask the security tool for them without a prompt.
func System() Store { return securityStore{service: Service} }

type securityStore struct{ service string }

func (s securityStore) Set(account string, secret []byte) error {
	if err := CheckAccount(account); err != nil {
		return err
	}
	// The secret is base64-encoded so it is a single token, and it is sent
	// on stdin through interactive mode so it never appears in the process
	// list, which a command-line argument would.
	encoded := base64.StdEncoding.EncodeToString(secret)
	script := fmt.Sprintf("add-generic-password -U -s %s -a %s -w %s\n", s.service, account, encoded)
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, securityTool, "-i")
	cmd.Stdin = strings.NewReader(script)
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("store key in the keychain: %w", err)
	}
	// Interactive mode does not report a failed command through its exit
	// status, so read the item back to be sure it was stored intact.
	got, err := s.Get(account)
	if err != nil {
		return fmt.Errorf("store key in the keychain: %w", err)
	}
	if !bytes.Equal(got, secret) {
		return errors.New("store key in the keychain: the stored item does not match what was written")
	}
	return nil
}

func (s securityStore) Get(account string) ([]byte, error) {
	if err := CheckAccount(account); err != nil {
		return nil, err
	}
	out, err := s.run("find-generic-password", "-s", s.service, "-a", account, "-w")
	if err != nil {
		return nil, err
	}
	secret, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(out)))
	if err != nil {
		return nil, errors.New("keychain item is not in the format playship writes")
	}
	return secret, nil
}

func (s securityStore) Delete(account string) error {
	if err := CheckAccount(account); err != nil {
		return err
	}
	_, err := s.run("delete-generic-password", "-s", s.service, "-a", account)
	return err
}

// run executes the security tool. Its output is never included in errors:
// for find-generic-password it is the secret.
func (s securityStore) run(args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, securityTool, args...).Output()
	if err == nil {
		return out, nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) && exitErr.ExitCode() == errSecItemNotFound {
		return nil, ErrNotFound
	}
	return nil, fmt.Errorf("keychain: security %s failed: %w", args[0], err)
}
