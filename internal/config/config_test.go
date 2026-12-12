package config

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestSaveLoadRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "config.json")
	t.Setenv(EnvPath, path)

	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Profiles) != 0 || cfg.FilePath() != path {
		t.Fatalf("fresh config = %+v", cfg)
	}
	cfg.Set("work", Profile{ServiceAccount: "/keys/work.json", Package: "com.example.work"})
	cfg.Set("personal", Profile{ServiceAccount: "/keys/me.json"})
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}

	if runtime.GOOS != "windows" {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if perm := info.Mode().Perm(); perm != 0o600 {
			t.Errorf("config permissions = %o, want 600", perm)
		}
	}

	loaded, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if loaded.DefaultProfile != "work" {
		t.Errorf("DefaultProfile = %q, want the first profile saved", loaded.DefaultProfile)
	}
	p, name, ok := loaded.Resolve("")
	if !ok || name != "work" || p.Package != "com.example.work" {
		t.Errorf("Resolve(\"\") = %+v, %q, %v", p, name, ok)
	}
	if _, _, ok := loaded.Resolve("missing"); ok {
		t.Error("Resolve(missing) should not be ok")
	}
	if got := loaded.Names(); len(got) != 2 || got[0] != "personal" || got[1] != "work" {
		t.Errorf("Names = %v", got)
	}
}

func TestSaveReplacesCompleteFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	t.Setenv(EnvPath, path)
	if err := os.WriteFile(path, []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	// A reader of the previous file must still see a complete document.
	previous := filepath.Join(dir, "previous.json")
	if err := os.Link(path, previous); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	cfg.Set("work", Profile{Policy: "read-only"})
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(previous); err != nil || string(data) != "{}" {
		t.Error("old config was overwritten in place")
	}
	if got, err := Load(); err != nil || got.Profiles["work"].Policy != "read-only" {
		t.Errorf("new config did not replace the old one: %v", err)
	}
	if runtime.GOOS != "windows" {
		if st, err := os.Stat(path); err != nil || st.Mode().Perm() != 0o600 {
			t.Error("new config is not private")
		}
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 2 {
		t.Error("save left a temporary file")
	}
}

func TestSaveFollowsConfigSymlink(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "shared.json")
	if err := os.WriteFile(target, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "config.json")
	if err := os.Symlink(filepath.Base(target), link); err != nil {
		t.Skipf("cannot create symlinks: %v", err)
	}
	t.Setenv(EnvPath, link)
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	cfg.Set("work", Profile{})
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Readlink(link); err != nil {
		t.Fatal("config symlink was replaced")
	}
	t.Setenv(EnvPath, target)
	if got, err := Load(); err != nil || got.DefaultProfile != "work" {
		t.Errorf("config target was not updated: %v", err)
	}
}

func TestSaveFirstConfigThroughSymlinks(t *testing.T) {
	dir := t.TempDir()
	for from, to := range map[string]string{"config.json": "next.json", "next.json": "target.json"} {
		if err := os.Symlink(to, filepath.Join(dir, from)); err != nil {
			t.Skipf("cannot create symlinks: %v", err)
		}
	}
	t.Setenv(EnvPath, filepath.Join(dir, "config.json"))
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	cfg.Set("work", Profile{})
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
	t.Setenv(EnvPath, filepath.Join(dir, "target.json"))
	if got, err := Load(); err != nil || got.DefaultProfile != "work" {
		t.Errorf("config target was not created: %v", err)
	}
}

func TestSaveRelativeLinkInsideLinkedDirectory(t *testing.T) {
	dir := t.TempDir()
	nested := filepath.Join(dir, "physical", "nested")
	if err := os.MkdirAll(nested, 0o700); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(dir, "alias")
	if err := os.Symlink(nested, alias); err != nil {
		t.Skipf("cannot create symlinks: %v", err)
	}
	if err := os.Symlink(filepath.Join("..", "shared.json"), filepath.Join(nested, "config.json")); err != nil {
		t.Fatal(err)
	}
	// Traversing .. must start from the actual parent of the file link.
	sibling := filepath.Join(dir, "shared.json")
	if err := os.WriteFile(sibling, []byte("unrelated"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(EnvPath, filepath.Join(alias, "config.json"))
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	cfg.Set("work", Profile{})
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(sibling); err != nil || string(data) != "unrelated" {
		t.Error("overwrote the directory alias's sibling")
	}
	if got, err := Load(); err != nil || got.DefaultProfile != "work" {
		t.Errorf("could not reload the saved profile through the same path: %v", err)
	}
}

func TestStaleConfigCannotReplaceNewerFile(t *testing.T) {
	dir := t.TempDir()
	t.Setenv(EnvPath, filepath.Join(dir, "config.json"))
	first, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	second, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	first.Set("a", Profile{})
	if err := first.Save(); err != nil {
		t.Fatal(err)
	}
	first.Set("b", Profile{})
	if err := first.Save(); err != nil {
		t.Fatal(err)
	}
	second.Set("c", Profile{})
	if err := second.Save(); err == nil {
		t.Fatal("stale save should have failed")
	}
	if got, err := Load(); err != nil || len(got.Profiles) != 2 || got.DefaultProfile != "a" {
		t.Errorf("newer config lost: %v", err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
		t.Error("conflict left temporary files")
	}
}

func TestRemoveMovesDefault(t *testing.T) {
	cfg := &Config{}
	cfg.Set("a", Profile{})
	cfg.Set("b", Profile{})
	if !cfg.Remove("a") {
		t.Fatal("Remove(a) = false")
	}
	if cfg.DefaultProfile != "b" {
		t.Errorf("DefaultProfile = %q, want b", cfg.DefaultProfile)
	}
	if cfg.Remove("a") {
		t.Error("removing a missing profile should return false")
	}
	cfg.Remove("b")
	if _, _, ok := cfg.Resolve(""); ok {
		t.Error("an empty config should resolve nothing")
	}
}

func TestLoadRejectsInvalidJSON(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(EnvPath, path)
	if _, err := Load(); err == nil {
		t.Error("expected a parse error")
	}
}

func TestPathPrecedence(t *testing.T) {
	t.Setenv(EnvPath, "")
	t.Setenv("XDG_CONFIG_HOME", "/xdg")
	got, err := Path()
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join("/xdg", "playship", "config.json"); got != want {
		t.Errorf("Path = %q, want %q", got, want)
	}
}
