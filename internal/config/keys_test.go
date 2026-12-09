package config

import (
	"strings"
	"testing"
)

const keysTestBase = `
version = 1
active_profile = "default"

[profiles.default]
base_url = "https://example.atlassian.net"
email = "person@example.com"
api_token = "secret"

[queries]
default_project = "SERV"
default_board_id = 2905
`

func TestDefaultsUseCtrlSAsSubmitKey(t *testing.T) {
	if got := Defaults().Keys.Submit; got != "ctrl+s" {
		t.Fatalf("Defaults().Keys.Submit = %q, want ctrl+s", got)
	}
}

func TestLoadWithoutKeysSectionKeepsCtrlS(t *testing.T) {
	cfg, err := Load(LoadOptions{Path: writeConfig(t, keysTestBase)})
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.Keys.Submit != "ctrl+s" {
		t.Fatalf("Keys.Submit = %q, want ctrl+s", cfg.Keys.Submit)
	}
}

func TestLoadReadsAndNormalizesSubmitKey(t *testing.T) {
	cfg, err := Load(LoadOptions{Path: writeConfig(t, keysTestBase+`
[keys]
submit = " Alt+Ctrl+O "
`)})
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.Keys.Submit != "ctrl+alt+o" {
		t.Fatalf("Keys.Submit = %q, want ctrl+alt+o", cfg.Keys.Submit)
	}
}

func TestLoadRejectsInvalidSubmitKey(t *testing.T) {
	for _, value := range []string{"ctrl+r", "ctrl+banana", "x", "hyper+x"} {
		t.Run(value, func(t *testing.T) {
			_, err := Load(LoadOptions{Path: writeConfig(t, keysTestBase+"\n[keys]\nsubmit = \""+value+"\"\n")})
			if err == nil || !IsValidationError(err) || !strings.Contains(err.Error(), "keys submit") {
				t.Fatalf("Load() error = %v, want keys submit validation error", err)
			}
		})
	}
}

func TestLoadEditableKeepsInvalidSubmitKeyAsProblem(t *testing.T) {
	cfg, _, problems, err := LoadEditable(LoadOptions{Path: writeConfig(t, keysTestBase+`
[keys]
submit = "ctrl+c"
`)})
	if err != nil {
		t.Fatalf("LoadEditable() error = %v", err)
	}
	if cfg.Keys.Submit != "ctrl+c" {
		t.Fatalf("Keys.Submit = %q, want raw ctrl+c so the editor can fix it", cfg.Keys.Submit)
	}
	if len(problems) != 1 || !strings.Contains(problems[0], "already bound") {
		t.Fatalf("problems = %#v, want one already-bound problem", problems)
	}
}

func TestValidateSubmitKey(t *testing.T) {
	valid := map[string]string{
		"ctrl+s":       "ctrl+s",
		"CTRL+O":       "ctrl+o",
		"alt+s":        "alt+s",
		"shift+ctrl+q": "ctrl+shift+q",
		"f2":           "f2",
		"shift+f5":     "shift+f5",
		"ctrl+]":       "ctrl+]",
		"alt+enter":    "alt+enter",
	}
	for input, want := range valid {
		got, err := ValidateSubmitKey(input)
		if err != nil || got != want {
			t.Fatalf("ValidateSubmitKey(%q) = %q, %v; want %q", input, got, err, want)
		}
	}
	invalid := map[string]string{
		"":            "empty",
		"   ":         "empty",
		"ctrl+":       "unknown key name",
		"ctrl+ctrl+o": "repeats modifier",
		"cmd+o":       "unknown modifier",
		"ctrl+f99":    "unknown key name",
		"s":           "must use ctrl or alt",
		"enter":       "must use ctrl or alt",
		"shift+x":     "must use ctrl or alt",
		"ctrl+c":      "already bound",
		"ctrl+r":      "already bound",
		"ctrl+space":  "already bound",
		"ctrl+v":      "already bound",
		"ctrl+k":      "already bound",
		"alt+b":       "already bound",
		"shift+tab":   "must use ctrl or alt",
	}
	for input, want := range invalid {
		_, err := ValidateSubmitKey(input)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("ValidateSubmitKey(%q) error = %v, want %q", input, err, want)
		}
	}
}

func TestValidateReportsBadSubmitKey(t *testing.T) {
	cfg := Defaults()
	cfg.BaseURL = "https://example.atlassian.net"
	cfg.Email = "person@example.com"
	cfg.APIToken = "secret"
	cfg.DefaultProject = "SERV"
	cfg.Views = DefaultViews("SERV")
	cfg.Keys.Submit = "ctrl+y"
	err := Validate(cfg)
	if err == nil || !strings.Contains(err.Error(), "keys submit \"ctrl+y\" is already bound") {
		t.Fatalf("Validate() error = %v", err)
	}
}
