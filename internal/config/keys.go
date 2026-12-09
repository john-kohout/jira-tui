package config

import (
	"fmt"
	"strings"
)

// DefaultSubmitKey is the key that submits the focused form or dialog.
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
	"ctrl+o":        true,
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
	"ctrl+left":     true,
	"ctrl+right":    true,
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

func functionKey(key string) bool {
	if len(key) < 2 || key[0] != 'f' {
		return false
	}
	n := 0
	for _, char := range key[1:] {
		if char < '0' || char > '9' {
			return false
		}
		n = n*10 + int(char-'0')
	}
	return n >= 1 && n <= 20
}

// ValidateSubmitKey reports an error when the submit key is empty, types
// text, or collides with a fixed binding. The key must be written the way
// Bubble Tea reports it, for example ctrl+q, alt+s, or f2.
func ValidateSubmitKey(key string) error {
	if key == "" {
		return fmt.Errorf("keys submit is required")
	}
	if key == DefaultSubmitKey {
		return nil
	}
	if !strings.HasPrefix(key, "ctrl+") && !strings.HasPrefix(key, "alt+") && !functionKey(key) {
		return fmt.Errorf("keys submit must use ctrl, alt, or a function key")
	}
	if reservedKeys[key] {
		return fmt.Errorf("keys submit %q is already bound", key)
	}
	return nil
}

func applyKeys(keys *Keys, cfg keysConfig) {
	if submit := strings.TrimSpace(cfg.Submit); submit != "" {
		keys.Submit = submit
	}
}
