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
