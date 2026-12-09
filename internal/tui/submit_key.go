package tui

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/jcharette/jira-tui/internal/config"
)

// WithKeys applies configurable key bindings. Only the submit key is
// configurable: it replaces ctrl+s everywhere ctrl+s submits, saves, or runs.
func WithKeys(keys config.Keys) Option {
	return func(m *Model) {
		key, err := config.ValidateSubmitKey(keys.Submit)
		if err != nil {
			key = config.DefaultSubmitKey
		}
		m.submitKeyBinding = key
	}
}

func (m Model) submitKey() string {
	if m.submitKeyBinding == "" {
		return config.DefaultSubmitKey
	}
	return m.submitKeyBinding
}

func (m Model) submitKeyRemapped() bool {
	return m.submitKey() != config.DefaultSubmitKey
}

// remapSubmitKey translates the configured submit key into the internal
// ctrl+s action every submit handler matches on. When the submit key is
// remapped, a raw ctrl+s is swallowed so it no longer submits. ok is false
// when the key must be dropped.
func (m Model) remapSubmitKey(msg tea.KeyMsg) (tea.KeyMsg, bool) {
	if !m.submitKeyRemapped() {
		return msg, true
	}
	switch msg.String() {
	case m.submitKey():
		if _, isPress := msg.(tea.KeyPressMsg); !isPress {
			return msg, false
		}
		return tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl}, true
	case config.DefaultSubmitKey:
		return msg, false
	}
	return msg, true
}

// withSubmitKey rewrites user-facing key hints that name ctrl+s as the submit
// key so they show the configured key.
func (m Model) withSubmitKey(text string) string {
	if !m.submitKeyRemapped() {
		return text
	}
	return replaceKeyToken(text, config.DefaultSubmitKey, m.submitKey())
}

func (m Model) withSubmitKeyBinding(binding keyBinding) keyBinding {
	if !m.submitKeyRemapped() {
		return binding
	}
	keys := make([]string, len(binding.Keys))
	for i, key := range binding.Keys {
		if key == config.DefaultSubmitKey {
			key = m.submitKey()
		}
		keys[i] = key
	}
	binding.Keys = keys
	binding.FooterKey = m.withSubmitKey(binding.FooterKey)
	return binding
}

// replaceKeyToken replaces whole-key occurrences of from with to. A key token
// is bounded by the text edges, whitespace, '/', or ','; this keeps
// "ctrl+space" intact when replacing "ctrl+s".
func replaceKeyToken(text, from, to string) string {
	if from == "" || !strings.Contains(text, from) {
		return text
	}
	var b strings.Builder
	start := 0
	for start < len(text) {
		offset := strings.Index(text[start:], from)
		if offset < 0 {
			break
		}
		index := start + offset
		end := index + len(from)
		b.WriteString(text[start:index])
		if keyTokenBoundary(text, index-1) && keyTokenBoundary(text, end) {
			b.WriteString(to)
		} else {
			b.WriteString(from)
		}
		start = end
	}
	b.WriteString(text[start:])
	return b.String()
}

func keyTokenBoundary(text string, index int) bool {
	if index < 0 || index >= len(text) {
		return true
	}
	switch text[index] {
	case ' ', '\t', '\n', '/', ',', '`':
		return true
	}
	return false
}
