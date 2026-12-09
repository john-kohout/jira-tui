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

func TestLoadReadsTrimmedSubmitKey(t *testing.T) {
	cfg, err := Load(LoadOptions{Path: writeConfig(t, keysTestBase+`
[keys]
submit = " ctrl+q "
`)})
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.Keys.Submit != "ctrl+q" {
		t.Fatalf("Keys.Submit = %q, want ctrl+q", cfg.Keys.Submit)
	}
}

func TestLoadRejectsInvalidSubmitKey(t *testing.T) {
	for _, value := range []string{"ctrl+r", "CTRL+O", "x", "hyper+x"} {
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
	for _, input := range []string{"ctrl+s", "ctrl+q", "alt+s", "ctrl+alt+o", "f2", "f20", "ctrl+]", "alt+enter"} {
		if err := ValidateSubmitKey(input); err != nil {
			t.Fatalf("ValidateSubmitKey(%q) error = %v, want nil", input, err)
		}
	}
	invalid := map[string]string{
		"":           "required",
		"s":          "must use ctrl, alt",
		"CTRL+O":     "must use ctrl, alt",
		"enter":      "must use ctrl, alt",
		"shift+x":    "must use ctrl, alt",
		"shift+tab":  "must use ctrl, alt",
		"f0":         "must use ctrl, alt",
		"f21":        "must use ctrl, alt",
		"ctrl+c":     "already bound",
		"ctrl+r":     "already bound",
		"ctrl+space": "already bound",
		"ctrl+v":     "already bound",
		"ctrl+k":     "already bound",
		"ctrl+o":     "already bound",
		"alt+b":      "already bound",
		"ctrl+left":  "already bound",
		"ctrl+right": "already bound",
	}
	for input, want := range invalid {
		err := ValidateSubmitKey(input)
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
