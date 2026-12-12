// Package config stores playship's named profiles on disk.
//
// The config file never contains key material: a profile only records where
// the key can be found (a file path, the system keychain, or a command that
// prints it), an optional default package name and the developer account's
// reports bucket.
package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
)

// EnvPath overrides the config file location.
const EnvPath = "PLAYSHIP_CONFIG"

// DefaultProfileName is used when a profile is saved without a name.
const DefaultProfileName = "default"

// Profile is one named set of defaults.
type Profile struct {
	// ServiceAccount is the absolute path to a service account key file.
	ServiceAccount string `json:"service_account,omitempty"`
	// Keychain means the key is stored in the system keychain under this
	// profile's name.
	Keychain bool `json:"keychain,omitempty"`
	// KeyCommand is a shell command that prints the key file's content.
	KeyCommand string `json:"key_command,omitempty"`
	// Policy limits what this profile may do: "", "full", "dry-run" or
	// "read-only".
	Policy string `json:"policy,omitempty"`
	// Package is the default application package name.
	Package string `json:"package,omitempty"`
	// ReportsBucket is the Cloud Storage bucket with the developer
	// account's bulk reports, e.g. pubsite_prod_rev_01234567890987654321.
	ReportsBucket string `json:"reports_bucket,omitempty"`
}

// Config is the on-disk configuration.
type Config struct {
	DefaultProfile string             `json:"default_profile,omitempty"`
	Profiles       map[string]Profile `json:"profiles,omitempty"`

	path     string
	original []byte
}

// Path returns the config file location.
//
// Order: $PLAYSHIP_CONFIG, $XDG_CONFIG_HOME/playship/config.json,
// %AppData%\playship\config.json on Windows, ~/.config/playship/config.json.
func Path() (string, error) {
	if p := os.Getenv(EnvPath); p != "" {
		return p, nil
	}
	if xdg := os.Getenv("XDG_CONFIG_HOME"); xdg != "" {
		return filepath.Join(xdg, "playship", "config.json"), nil
	}
	if runtime.GOOS == "windows" {
		dir, err := os.UserConfigDir()
		if err != nil {
			return "", fmt.Errorf("locate config directory: %w", err)
		}
		return filepath.Join(dir, "playship", "config.json"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("locate home directory: %w", err)
	}
	return filepath.Join(home, ".config", "playship", "config.json"), nil
}

// Load reads the config file. A missing file yields an empty config.
func Load() (*Config, error) {
	path, err := Path()
	if err != nil {
		return nil, err
	}
	cfg := &Config{Profiles: map[string]Profile{}, path: path}
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return cfg, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read config: %w", err)
	}
	if err := json.Unmarshal(data, cfg); err != nil {
		return nil, fmt.Errorf("parse config %s: %w", path, err)
	}
	cfg.original = data
	if cfg.Profiles == nil {
		cfg.Profiles = map[string]Profile{}
	}
	return cfg, nil
}

// FilePath returns the path this config was loaded from.
func (c *Config) FilePath() string { return c.path }

// CheckUnchanged catches edits made while a command was waiting for
// credentials or a network response. This is not an interprocess lock.
func (c *Config) CheckUnchanged() error {
	data, err := os.ReadFile(c.path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("recheck config: %w", err)
	}
	wasMissing := c.original == nil
	if wasMissing != errors.Is(err, fs.ErrNotExist) || !bytes.Equal(c.original, data) {
		return errors.New("config changed during this command. Check the saved profiles and retry")
	}
	return nil
}

// Follow a linked config instead of replacing the link. The final file
// need not exist on the first save, so EvalSymlinks alone is insufficient.
func saveTarget(path string) (string, error) {
	for range 40 {
		// Resolve directory links before interpreting .. in a relative
		// target. Cleaning the path first can select an unrelated file.
		dir, file := filepath.Split(path)
		if dir != "" {
			parent, err := filepath.EvalSymlinks(dir)
			if err != nil {
				return "", err
			}
			path = filepath.Join(parent, file)
		}
		info, err := os.Lstat(path)
		if errors.Is(err, fs.ErrNotExist) {
			return path, nil
		}
		if err != nil {
			return "", err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			target, err := os.Readlink(path)
			if err != nil {
				return "", err
			}
			if !filepath.IsAbs(target) {
				parent, _ := filepath.Split(path)
				target = parent + target // leave intermediate links and .. for EvalSymlinks
			}
			path = target
			continue
		}
		if !info.Mode().IsRegular() {
			return "", fmt.Errorf("config %s is not a regular file", path)
		}
		// Rename checks the parent directory, so explicitly respect a
		// config the owner has marked read-only.
		if info.Mode().Perm()&0o222 == 0 {
			return "", fmt.Errorf("config %s is read-only", path)
		}
		return path, nil
	}
	return "", errors.New("too many symbolic links in config path")
}

// Save writes a private temporary file beside the config, then replaces
// the old document only after the new one has been written and closed.
func (c *Config) Save() error {
	if c.path == "" {
		return errors.New("config has no path")
	}
	if dir, _ := filepath.Split(c.path); dir != "" {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return fmt.Errorf("create config directory: %w", err)
		}
	}
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	path, err := saveTarget(c.path)
	if err != nil {
		return fmt.Errorf("resolve config: %w", err)
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".playship-config-*")
	if err != nil {
		return fmt.Errorf("create temporary config: %w", err)
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return fmt.Errorf("write config: %w", err)
	}
	if err := c.CheckUnchanged(); err != nil {
		return err
	}
	if err := os.Rename(f.Name(), path); err != nil {
		return fmt.Errorf("replace config: %w", err)
	}
	c.original = data
	return nil
}

// Resolve returns the named profile, or the default profile when name is
// empty. ok is false when there is nothing to return.
func (c *Config) Resolve(name string) (profile Profile, resolved string, ok bool) {
	if name == "" {
		name = c.DefaultProfile
	}
	if name == "" {
		return Profile{}, "", false
	}
	p, ok := c.Profiles[name]
	return p, name, ok
}

// Set stores a profile and makes it the default if none is set.
func (c *Config) Set(name string, p Profile) {
	if c.Profiles == nil {
		c.Profiles = map[string]Profile{}
	}
	c.Profiles[name] = p
	if c.DefaultProfile == "" {
		c.DefaultProfile = name
	}
}

// Remove deletes a profile. It reports whether the profile existed.
func (c *Config) Remove(name string) bool {
	if _, ok := c.Profiles[name]; !ok {
		return false
	}
	delete(c.Profiles, name)
	if c.DefaultProfile == name {
		c.DefaultProfile = ""
		if names := c.Names(); len(names) > 0 {
			c.DefaultProfile = names[0]
		}
	}
	return true
}

// Names returns the profile names in sorted order.
func (c *Config) Names() []string {
	names := make([]string, 0, len(c.Profiles))
	for n := range c.Profiles {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}
