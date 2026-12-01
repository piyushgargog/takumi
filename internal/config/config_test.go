package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestExpandEnv(t *testing.T) {
	os.Setenv("YANTRA_TEST_KEY", "sk-secret")
	defer os.Unsetenv("YANTRA_TEST_KEY")
	cfg := &Config{Providers: []ProviderConfig{{Name: "anthropic", APIKey: "${YANTRA_TEST_KEY}"}}}
	cfg.expandEnv()
	if cfg.Providers[0].APIKey != "sk-secret" {
		t.Errorf("APIKey = %q", cfg.Providers[0].APIKey)
	}
}

func TestSaveLoadRoundTrip(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	cfg := defaultConfig()
	cfg.Mode = "approve"
	if err := Save(cfg); err != nil {
		t.Fatal(err)
	}
	// config.yaml must not be world-readable (may hold keys)
	fi, err := os.Stat(filepath.Join(home, ".takumi", "config.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm()&0o077 != 0 {
		t.Errorf("config perms = %o, want 0600", fi.Mode().Perm())
	}

	loaded, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Mode != "approve" {
		t.Errorf("Mode = %q", loaded.Mode)
	}
	if loaded.Provider("anthropic") == nil {
		t.Error("anthropic provider missing")
	}
	if loaded.MaxTurns != 25 {
		t.Errorf("MaxTurns = %d", loaded.MaxTurns)
	}
}
