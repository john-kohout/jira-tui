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
var reservedKeys = map[string]string{
	"ctrl+@":        "select text",
	"ctrl+a":        "line start",
	"ctrl+b":        "bold / page up / cursor left",
	"ctrl+c":        "quit / post comment",
	"ctrl+d":        "diagnostics / delete forward",
	"ctrl+e":        "italic / line end",
	"ctrl+f":        "page down / cursor right",
	"ctrl+g":        "inline code",
	"ctrl+h":        "delete backward",
	"ctrl+i":        "tab",
	"ctrl+j":        "newline",
	"ctrl+k":        "delete to line end",
	"ctrl+l":        "bullet",
	"ctrl+m":        "enter",
	"ctrl+n":        "notifications / next line",
	"ctrl+p":        "previous line",
	"ctrl+r":        "refine with Claude",
	"ctrl+space":    "select text",
	"ctrl+t":        "transpose characters",
	"ctrl+u":        "delete to line start",
	"ctrl+v":        "paste / save view",
	"ctrl+w":        "delete word backward",
	"ctrl+x":        "clear notifications",
	"ctrl+y":        "copy",
	"ctrl+[":        "escape",
	"ctrl+home":     "input start",
	"ctrl+end":      "input end",
	"alt+b":         "word backward",
	"alt+c":         "capitalize word",
	"alt+d":         "delete word forward",
	"alt+f":         "word forward",
	"alt+l":         "lowercase word",
	"alt+u":         "uppercase word",
	"alt+<":         "input start",
	"alt+>":         "input end",
	"alt+left":      "word backward",
	"alt+right":     "word forward",
	"alt+backspace": "delete word backward",
	"alt+delete":    "delete word forward",
	"shift+tab":     "previous field",
	"shift+left":    "select text",
	"shift+right":   "select text",
	"shift+up":      "select text",
	"shift+down":    "select text",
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
		return "", fmt.Errorf("key is empty")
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
				return "", fmt.Errorf("key %q repeats modifier %s", value, part)
			}
			mods[part] = true
		default:
			return "", fmt.Errorf("key %q has unknown modifier %q (use ctrl, alt, or shift)", value, part)
		}
	}
	if !validBaseKey(base) {
		return "", fmt.Errorf("key %q has unknown key name %q", value, base)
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
		return "", fmt.Errorf("keys submit %q must use ctrl or alt, or be a function key, so it does not clash with typing and navigation", key)
	}
	if use, ok := reservedKeys[key]; ok {
		return "", fmt.Errorf("keys submit %q is already bound (%s)", key, use)
	}
	return key, nil
}

// IsReservedKey reports whether a key is a fixed TUI or text-editor binding.
func IsReservedKey(key string) bool {
	_, ok := reservedKeys[key]
	return ok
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
