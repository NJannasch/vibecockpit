package tui

import (
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"vibecockpit/internal/config"
	"vibecockpit/internal/provider"
)

func TestRemovedShortcutsCannotOpenBoardsOrOverrideModels(t *testing.T) {
	for _, key := range []rune{'b', 'm'} {
		m := New(config.Default(), nil)
		m.filtered = []provider.Session{{ID: "session", Model: "original-model"}}
		updated, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{key}})
		got := updated.(Model)
		if got.state != viewList || got.action.Kind != "" || cmd != nil {
			t.Fatalf("removed key %q triggered action: %+v", key, got.action)
		}
	}
}

func TestNativeResumeRemainsAvailable(t *testing.T) {
	m := New(config.Default(), nil)
	m.filtered = []provider.Session{{ID: "session", Provider: "claude", Model: "original-model"}}
	updated, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	got := updated.(Model)
	if cmd == nil || got.action.Kind != "resume" || got.action.Session.ID != "session" || got.action.Session.Model != "original-model" {
		t.Fatalf("native resume lost session identity: %+v", got.action)
	}
}
