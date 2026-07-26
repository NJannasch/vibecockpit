package harness

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"vibecockpit/internal/board"
	"vibecockpit/internal/config"
)

// fakeGitHub stubs the ghExec seam. issues/prs are returned as JSON for
// the matching `gh ... list` invocation.
func fakeGitHub(t *testing.T, issues []ghIssue, prs []ghPR) {
	t.Helper()
	orig := ghExec
	t.Cleanup(func() { ghExec = orig })
	ghExec = func(args ...string) ([]byte, error) {
		joined := strings.Join(args, " ")
		switch {
		case strings.Contains(joined, "issue list"):
			return json.Marshal(issues)
		case strings.Contains(joined, "pr list"):
			return json.Marshal(prs)
		}
		return nil, fmt.Errorf("unexpected gh call: %s", joined)
	}
}

// setupBoard points the board dir at a temp XDG_CONFIG_HOME and creates
// one board named "test".
func setupBoard(t *testing.T) *config.Config {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if _, err := board.CreateBoard("test", "/tmp/proj"); err != nil {
		t.Fatal(err)
	}
	return &config.Config{
		GitHubSync: []config.GitHubSyncConfig{{Repo: "o/r", Board: "test"}},
	}
}

func loadBoard(t *testing.T, cfg *config.Config) *board.Board {
	t.Helper()
	boards, err := board.Discover(cfg.NewProjectDir)
	if err != nil {
		t.Fatal(err)
	}
	b := board.FindBoard(boards, "test")
	if b == nil {
		t.Fatal("board not found")
	}
	return b
}

func TestSyncCreatesTasks(t *testing.T) {
	cfg := setupBoard(t)
	fakeGitHub(t,
		[]ghIssue{{Number: 42, Title: "Fix crash", Body: "it panics", URL: "https://x/42", State: "OPEN"}},
		[]ghPR{{Number: 7, Title: "Add feature", URL: "https://x/7", State: "OPEN"}},
	)

	created, err := NewGitHubSync(cfg).syncRepo(cfg.GitHubSync[0])
	if err != nil {
		t.Fatalf("syncRepo: %v", err)
	}
	if created != 2 {
		t.Fatalf("expected 2 created, got %d", created)
	}

	b := loadBoard(t, cfg)
	issue, _ := b.FindTaskByExternalRef("github:o/r#42")
	if issue == nil {
		t.Fatal("issue task not found")
	}
	if issue.Title != "Fix crash" || issue.Status != "backlog" {
		t.Errorf("issue task: title=%q status=%q", issue.Title, issue.Status)
	}
	if issue.ExternalURL != "https://x/42" || issue.Description != "it panics" {
		t.Errorf("issue task fields: url=%q desc=%q", issue.ExternalURL, issue.Description)
	}
	if pr, _ := b.FindTaskByExternalRef("github:o/r#7"); pr == nil {
		t.Error("pr task not found")
	}
}

func TestSyncDedup(t *testing.T) {
	cfg := setupBoard(t)
	issues := []ghIssue{{Number: 1, Title: "A", URL: "https://x/1", State: "OPEN"}}
	fakeGitHub(t, issues, nil)

	g := NewGitHubSync(cfg)
	for i := 0; i < 2; i++ {
		created, err := g.syncRepo(cfg.GitHubSync[0])
		if err != nil {
			t.Fatalf("syncRepo: %v", err)
		}
		if i == 1 && created != 0 {
			t.Errorf("second sync created %d tasks, want 0", created)
		}
	}
	if b := loadBoard(t, cfg); len(b.Tasks) != 1 {
		t.Errorf("expected 1 task after two syncs, got %d", len(b.Tasks))
	}
}

func TestSyncClosesTask(t *testing.T) {
	cfg := setupBoard(t)
	fakeGitHub(t, []ghIssue{{Number: 1, Title: "A", URL: "https://x/1", State: "OPEN"}}, nil)
	g := NewGitHubSync(cfg)
	if _, err := g.syncRepo(cfg.GitHubSync[0]); err != nil {
		t.Fatal(err)
	}

	fakeGitHub(t, []ghIssue{{Number: 1, Title: "A", URL: "https://x/1", State: "CLOSED"}}, nil)
	created, err := g.syncRepo(cfg.GitHubSync[0])
	if err != nil {
		t.Fatal(err)
	}
	if created != 0 {
		t.Errorf("closed sync created %d tasks", created)
	}
	task, _ := loadBoard(t, cfg).FindTaskByExternalRef("github:o/r#1")
	if task.Status != "done" {
		t.Errorf("status = %q, want done", task.Status)
	}
}

func TestSyncSkipsAlreadyClosed(t *testing.T) {
	cfg := setupBoard(t)
	fakeGitHub(t,
		[]ghIssue{{Number: 1, Title: "Old", URL: "https://x/1", State: "CLOSED"}},
		[]ghPR{{Number: 2, Title: "Merged PR", URL: "https://x/2", State: "MERGED"}},
	)
	created, err := NewGitHubSync(cfg).syncRepo(cfg.GitHubSync[0])
	if err != nil {
		t.Fatal(err)
	}
	if created != 0 {
		t.Errorf("imported %d closed items, want 0", created)
	}
	if b := loadBoard(t, cfg); len(b.Tasks) != 0 {
		t.Errorf("expected empty board, got %d tasks", len(b.Tasks))
	}
}

func TestSyncAutoDispatch(t *testing.T) {
	cfg := setupBoard(t)
	cfg.GitHubSync[0].AutoDispatch = true
	fakeGitHub(t, []ghIssue{{Number: 1, Title: "A", URL: "https://x/1", State: "OPEN"}}, nil)
	if _, err := NewGitHubSync(cfg).syncRepo(cfg.GitHubSync[0]); err != nil {
		t.Fatal(err)
	}
	task, _ := loadBoard(t, cfg).FindTaskByExternalRef("github:o/r#1")
	if task == nil || task.Status != "claimed" {
		t.Errorf("task = %+v, want status claimed", task)
	}
}

func TestSyncAppliesPlaybook(t *testing.T) {
	cfg := setupBoard(t)
	cfg.GitHubSync[0].Playbook = "ci-fixer"
	cfg.Templates = map[string]config.TaskTemplate{
		"ci-fixer": {
			Role:        "fixer",
			Priority:    "high",
			Description: "Fix the failing CI:",
			Acceptance:  []string{"run: make check"},
		},
	}
	fakeGitHub(t, []ghIssue{{Number: 1, Title: "A", Body: "logs here", URL: "https://x/1", State: "OPEN"}}, nil)
	if _, err := NewGitHubSync(cfg).syncRepo(cfg.GitHubSync[0]); err != nil {
		t.Fatal(err)
	}
	task, _ := loadBoard(t, cfg).FindTaskByExternalRef("github:o/r#1")
	if task == nil {
		t.Fatal("task not created")
	}
	if task.Role != "fixer" || task.Priority != "high" {
		t.Errorf("role/priority = %q/%q", task.Role, task.Priority)
	}
	if !strings.HasPrefix(task.Description, "Fix the failing CI:\n\nlogs here") {
		t.Errorf("description = %q, want playbook prefix + issue body", task.Description)
	}
	if len(task.Acceptance) != 1 || task.Acceptance[0] != "run: make check" {
		t.Errorf("acceptance = %v", task.Acceptance)
	}

	// unknown playbook names must not block syncing
	cfg.GitHubSync[0].Playbook = "nope"
	fakeGitHub(t, []ghIssue{{Number: 2, Title: "B", URL: "https://x/2", State: "OPEN"}}, nil)
	if _, err := NewGitHubSync(cfg).syncRepo(cfg.GitHubSync[0]); err != nil {
		t.Fatal(err)
	}
	if task, _ := loadBoard(t, cfg).FindTaskByExternalRef("github:o/r#2"); task == nil || task.Role != "" {
		t.Errorf("unknown playbook: task = %+v, want plain task", task)
	}
}

func TestSyncLabelFlag(t *testing.T) {
	cfg := setupBoard(t)
	cfg.GitHubSync[0].Label = "agent"
	var gotArgs string
	orig := ghExec
	t.Cleanup(func() { ghExec = orig })
	ghExec = func(args ...string) ([]byte, error) {
		joined := strings.Join(args, " ")
		if strings.Contains(joined, "issue list") {
			gotArgs = joined
			return []byte("[]"), nil
		}
		if strings.Contains(joined, "pr list") {
			return []byte("[]"), nil
		}
		return nil, fmt.Errorf("unexpected: %s", joined)
	}
	if _, err := NewGitHubSync(cfg).syncRepo(cfg.GitHubSync[0]); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(gotArgs, "--label agent") {
		t.Errorf("label flag missing in: %s", gotArgs)
	}
}

func TestSyncMissingBoard(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	cfg := &config.Config{GitHubSync: []config.GitHubSyncConfig{{Repo: "o/r", Board: "nope"}}}
	fakeGitHub(t, nil, nil)
	if _, err := NewGitHubSync(cfg).syncRepo(cfg.GitHubSync[0]); err == nil {
		t.Error("expected error for missing board")
	}
}
