package terminal

import (
	"context"
	"testing"
	"time"

	"vibecockpit/internal/config"
	"vibecockpit/internal/provider"
)

type fakeProvider struct{}

func (fakeProvider) Name() string                                             { return "fake" }
func (fakeProvider) Icon() string                                             { return "" }
func (fakeProvider) NewCommand(string) (string, []string)                     { return "sh", nil }
func (fakeProvider) DeleteSession(string) error                               { return nil }
func (fakeProvider) ScanSessions(context.Context) ([]provider.Session, error) { return nil, nil }
func (fakeProvider) ResumeCommand(provider.Session) (string, []string) {
	return "sh", []string{"-c", "printf terminal-test; sleep 1"}
}

func TestManagerOpenListAndTerminate(t *testing.T) {
	m := New(2)
	info, err := m.Open(fakeProvider{}, provider.Session{
		ID: "session-1", Provider: "fake", ProjectPath: t.TempDir(), ProjectName: "demo",
	}, config.Default())
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	if info.ID == "" || info.Host != "local" || info.State != "running" {
		t.Fatalf("unexpected terminal info: %+v", info)
	}
	items := m.List()
	if len(items) != 1 || items[0].ID != info.ID {
		t.Fatalf("List() = %+v", items)
	}
	if !m.Close(info.ID, true) {
		t.Fatal("Close() = false")
	}
	if _, ok := m.Get(info.ID); ok {
		t.Fatal("terminated terminal remained in registry")
	}
}

func TestManagerLimitAndDetach(t *testing.T) {
	m := New(1)
	info, err := m.Open(fakeProvider{}, provider.Session{ID: "session-1", ProjectPath: t.TempDir()}, config.Default())
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	if _, err := m.Open(fakeProvider{}, provider.Session{ID: "session-2", ProjectPath: t.TempDir()}, config.Default()); err == nil {
		t.Fatal("expected terminal limit error")
	}
	if !m.Close(info.ID, false) {
		t.Fatal("detach returned false")
	}
	if _, ok := m.Get(info.ID); !ok {
		t.Fatal("detached terminal was removed")
	}
	m.CloseAll()
}

func TestTerminalTransitionsToExited(t *testing.T) {
	m := New(1)
	info, err := m.Open(fakeProvider{}, provider.Session{ID: "session-1", ProjectPath: t.TempDir()}, config.Default())
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer m.Close(info.ID, true)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		current, ok := m.Get(info.ID)
		if ok && current.State == "exited" {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	current, _ := m.Get(info.ID)
	t.Fatalf("terminal state = %q, want exited", current.State)
}

func TestManagerRenamesAndReordersTabs(t *testing.T) {
	m := New(3)
	first, err := m.Open(fakeProvider{}, provider.Session{ID: "first", ProjectPath: t.TempDir()}, config.Default())
	if err != nil {
		t.Fatalf("open first: %v", err)
	}
	second, err := m.Open(fakeProvider{}, provider.Session{ID: "second", ProjectPath: t.TempDir()}, config.Default())
	if err != nil {
		t.Fatalf("open second: %v", err)
	}
	defer m.CloseAll()
	if updated, ok := m.Rename(first.ID, "Review shell"); !ok || updated.Name != "Review shell" {
		t.Fatalf("Rename() = %+v, %v", updated, ok)
	}
	if !m.Move(second.ID, -1) {
		t.Fatal("Move() returned false")
	}
	items := m.List()
	if len(items) != 2 || items[0].ID != second.ID || items[1].Name != "Review shell" {
		t.Fatalf("ordered tabs = %+v", items)
	}
}
