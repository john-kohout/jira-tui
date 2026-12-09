package config

import (
	"fmt"
	"strings"
)

// DefaultSubmitKey is the key that submits, saves, or runs the focused form
// (query run, ticket create, worklog save, Ticket Assist apply, bug report open).
const DefaultSubmitKey = "ctrl+s"

// Keys holds the configurable key bindings. Only the submit key is
// configurable; every other binding is fixed.
type Keys struct {
	Submit string
}

type keysConfig struct {
	Submit string `toml:"submit"`
}

// DefaultKeys returns the built-in key bindings.
func DefaultKeys() Keys {
	return Keys{Submit: DefaultSubmitKey}
}

// reservedKeys lists every fixed binding the TUI (and the bubbles text editors
// it embeds) already uses on a screen where the submit key is active. The
// configured submit key replaces ctrl+s across the whole TUI, so it must not
// take over any of these.
var reservedKeys = map[string]bool{
	"ctrl+@":        true,
	"ctrl+a":        true,
	"ctrl+b":        true,
	"ctrl+c":        true,
	"ctrl+d":        true,
	"ctrl+e":        true,
	"ctrl+f":        true,
	"ctrl+g":        true,
	"ctrl+h":        true,
	"ctrl+i":        true,
	"ctrl+j":        true,
	"ctrl+k":        true,
	"ctrl+l":        true,
	"ctrl+m":        true,
	"ctrl+n":        true,
	"ctrl+p":        true,
	"ctrl+r":        true,
	"ctrl+space":    true,
	"ctrl+t":        true,
	"ctrl+u":        true,
	"ctrl+v":        true,
	"ctrl+w":        true,
	"ctrl+x":        true,
	"ctrl+y":        true,
	"ctrl+[":        true,
	"ctrl+home":     true,
	"ctrl+end":      true,
	"alt+b":         true,
	"alt+c":         true,
	"alt+d":         true,
	"alt+f":         true,
	"alt+l":         true,
	"alt+u":         true,
	"alt+<":         true,
	"alt+>":         true,
	"alt+left":      true,
	"alt+right":     true,
	"alt+backspace": true,
	"alt+delete":    true,
	"shift+tab":     true,
	"shift+left":    true,
	"shift+right":   true,
	"shift+up":      true,
	"shift+down":    true,
}

var namedKeys = map[string]bool{
	"enter": true, "tab": true, "esc": true, "space": true, "backspace": true, "delete": true,
	"insert": true, "home": true, "end": true, "pgup": true, "pgdown": true,
	"up": true, "down": true, "left": true, "right": true,
}

var modifierOrder = []string{"ctrl", "alt", "shift"}

// NormalizeKey parses a key binding such as "ctrl+o" or "Alt+S" and returns it
// in the form the terminal reports it (modifiers ordered ctrl, alt, shift).
func NormalizeKey(value string) (string, error) {
	value = strings.ToLower(strings.TrimSpace(value))
	if value == "" {
		return "", fmt.Errorf("key is required")
	}
	var parts []string
	if head, ok := strings.CutSuffix(value, "++"); ok {
		parts = append(strings.Split(head, "+"), "+")
	} else {
		parts = strings.Split(value, "+")
	}
	base := parts[len(parts)-1]
	mods := map[string]bool{}
	for _, part := range parts[:len(parts)-1] {
		switch part {
		case "ctrl", "alt", "shift":
			if mods[part] {
				return "", fmt.Errorf("repeated modifier %q", part)
			}
			mods[part] = true
		default:
			return "", fmt.Errorf("unknown modifier %q", part)
		}
	}
	if !validBaseKey(base) {
		return "", fmt.Errorf("unknown key %q", base)
	}
	var out []string
	for _, mod := range modifierOrder {
		if mods[mod] {
			out = append(out, mod)
		}
	}
	out = append(out, base)
	return strings.Join(out, "+"), nil
}

func validBaseKey(base string) bool {
	if namedKeys[base] || functionKey(base) {
		return true
	}
	runes := []rune(base)
	return len(runes) == 1 && runes[0] > ' ' && runes[0] < 0x7f
}

func functionKey(base string) bool {
	if len(base) < 2 || base[0] != 'f' {
		return false
	}
	n := 0
	for _, char := range base[1:] {
		if char < '0' || char > '9' {
			return false
		}
		n = n*10 + int(char-'0')
	}
	return n >= 1 && n <= 20
}

// ValidateSubmitKey returns the normalized submit key, or an error when the
// key is empty, unparseable, types text, or collides with a fixed binding.
func ValidateSubmitKey(value string) (string, error) {
	key, err := NormalizeKey(value)
	if err != nil {
		return "", fmt.Errorf("keys submit: %w", err)
	}
	if key == DefaultSubmitKey {
		return key, nil
	}
	parts := strings.Split(key, "+")
	base := parts[len(parts)-1]
	hasCtrlOrAlt := strings.HasPrefix(key, "ctrl+") || strings.HasPrefix(key, "alt+")
	if !hasCtrlOrAlt && !functionKey(base) {
		return "", fmt.Errorf("keys submit must use ctrl, alt, or a function key")
	}
	if reservedKeys[key] {
		return "", fmt.Errorf("keys submit %q is already bound", key)
	}
	return key, nil
}

// applyKeys copies [keys] from the file. An invalid value is kept as written
// so Validate reports it and the config editor can still open to fix it.
func applyKeys(keys *Keys, cfg keysConfig) {
	if strings.TrimSpace(cfg.Submit) == "" {
		return
	}
	keys.Submit = submitKeyForSave(cfg.Submit)
}

func submitKeyForSave(value string) string {
	if key, err := NormalizeKey(value); err == nil {
		return key
	}
	return strings.TrimSpace(value)
}
