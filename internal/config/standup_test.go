package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jcharette/jira-tui/internal/secretstore"
)

const standupTestProfile = `
version = 1
active_profile = "default"

[profiles.default]
base_url = "https://example.atlassian.net"
email = "person@example.com"
api_token = "secret"

[queries]
default_project = "ABC"
`

func TestDefaultsUseTwoStandupStaleDays(t *testing.T) {
	if got := Defaults().Standup.StaleDays; got != 2 {
		t.Fatalf("default stale days = %d, want 2", got)
	}
	cfg, err := Load(LoadOptions{Path: writeConfig(t, standupTestProfile)})
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.Standup.StaleDays != 2 {
		t.Fatalf("stale days without [standup] = %d, want 2", cfg.Standup.StaleDays)
	}
}

func TestLoadReadsStandupStaleDays(t *testing.T) {
	cfg, err := Load(LoadOptions{Path: writeConfig(t, standupTestProfile+"\n[standup]\nstale_days = 3\n")})
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.Standup.StaleDays != 3 {
		t.Fatalf("stale days = %d, want 3", cfg.Standup.StaleDays)
	}
}

func TestLoadRejectsNegativeStandupStaleDays(t *testing.T) {
	_, err := Load(LoadOptions{Path: writeConfig(t, standupTestProfile+"\n[standup]\nstale_days = -1\n")})
	if err == nil || !strings.Contains(err.Error(), "standup stale_days") {
		t.Fatalf("err = %v, want stale_days validation error", err)
	}
}

func TestSaveWritesStandupStaleDays(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	cfg := Defaults()
	cfg.BaseURL = "https://example.atlassian.net"
	cfg.Email = "person@example.com"
	cfg.APIToken = "secret"
	cfg.DefaultProject = "ABC"
	cfg.DefaultJQL = DefaultJQLForProject("ABC")
	cfg.Standup.StaleDays = 4

	if err := SaveWithSecretStore(path, cfg, secretstore.NewMemoryStore()); err != nil {
		t.Fatalf("Save() error = %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}
	if !strings.Contains(string(data), "[standup]") || !strings.Contains(string(data), "stale_days = 4") {
		t.Fatalf("saved config missing standup stale_days:\n%s", string(data))
	}
}
