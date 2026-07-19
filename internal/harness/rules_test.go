package harness

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"vibecockpit/internal/board"
	"vibecockpit/internal/config"
)

// registerHooksForTest installs the rule engine and restores the
// previous board.OnMove afterwards (it is a package-level global).
func registerHooksForTest(t *testing.T, cfg *config.Config) {
	t.Helper()
	orig := board.OnMove
	t.Cleanup(func() { board.OnMove = orig })
	RegisterHooks(cfg)
}

func setupRuleBoard(t *testing.T) *board.Board {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	b, err := board.CreateBoard("test", "/tmp/proj")
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestEvalCondition(t *testing.T) {
	b := &board.Board{AutoReview: true}
	task := &board.Task{
		ID:          "fix-bug",
		Title:       "Fix the bug",
		Role:        "implement",
		Status:      "review",
		Priority:    "high",
		ExternalRef: "github:o/r#7",
	}
	cases := []struct {
		cond     string
		exitCode int
		want     bool
	}{
		{"", 0, true},
		{"  ", 1, true},
		{`task.role == "implement"`, 0, true},
		{`task.role == "critic"`, 0, false},
		{`task.role != "critic"`, 0, true},
		{`task.status == "review"`, 0, true},
		{`task.priority == "low"`, 0, false},
		{`task.external_ref == "github:o/r#7"`, 0, true},
		{"board.auto_review", 0, true},
		{`board.auto_review == "true"`, 0, true},
		{"task.role", 0, true},  // bare truthy field
		{"task.bogus", 0, false}, // unknown field is falsy
		{`run.exit_code == "0"`, 0, true},
		{`run.exit_code != "0"`, 1, true},
		{`task.role == "implement" && task.status == "review"`, 0, true},
		{`task.role == "implement" && task.status == "done"`, 0, false},
		{`task.role == "critic" && task.status == "done"`, 0, false},
	}
	for _, c := range cases {
		if got := evalCondition(c.cond, b, task, c.exitCode); got != c.want {
			t.Errorf("evalCondition(%q, exit=%d) = %v, want %v", c.cond, c.exitCode, got, c.want)
		}
	}
	// auto_review=false makes the bare term falsy
	b.AutoReview = false
	if evalCondition("board.auto_review", b, task, 0) {
		t.Error("board.auto_review should be falsy when false")
	}
}

func TestRuleSetRoleAndMoveOnReview(t *testing.T) {
	b := setupRuleBoard(t)
	cfg := &config.Config{}
	registerHooksForTest(t, cfg)

	b.Rules = []board.Rule{{
		On:   "task.review",
		If:   `task.role == "implement"`,
		Then: board.RuleAction{SetRole: "critic", Move: "claimed"},
	}}
	task := b.AddTask("implement feature", "high", "")
	if err := b.MoveTaskBy(task.ID, "in-progress", "test"); err != nil {
		t.Fatal(err)
	}
	// give the task a role, then move to review → rule should fire
	got, _ := b.FindTask(task.ID)
	got.Role = "implement"
	if err := b.MoveTaskBy(task.ID, "review", "test"); err != nil {
		t.Fatal(err)
	}

	got, _ = b.FindTask(task.ID)
	if got.Role != "critic" {
		t.Errorf("role = %q, want critic", got.Role)
	}
	if got.Status != "claimed" {
		t.Errorf("status = %q, want claimed", got.Status)
	}
}

func TestRuleConditionNotMet(t *testing.T) {
	b := setupRuleBoard(t)
	cfg := &config.Config{}
	registerHooksForTest(t, cfg)

	b.Rules = []board.Rule{{
		On:   "task.review",
		If:   `task.role == "implement"`,
		Then: board.RuleAction{SetRole: "critic", Move: "claimed"},
	}}
	task := b.AddTask("triage this", "medium", "")
	if err := b.MoveTaskBy(task.ID, "review", "test"); err != nil {
		t.Fatal(err)
	}
	got, _ := b.FindTask(task.ID)
	if got.Status != "review" {
		t.Errorf("status = %q, want review (rule should not fire)", got.Status)
	}
	if got.Role != "" {
		t.Errorf("role = %q, want empty", got.Role)
	}
}

func TestRuleCreateTaskWithPlaceholders(t *testing.T) {
	b := setupRuleBoard(t)
	cfg := &config.Config{}
	registerHooksForTest(t, cfg)

	b.Rules = []board.Rule{{
		On:   "task.done",
		Then: board.RuleAction{CreateTask: "Follow up on: {task.title}"},
	}}
	task := b.AddTask("ship it", "low", "")
	if err := b.MoveTaskBy(task.ID, "done", "test"); err != nil {
		t.Fatal(err)
	}
	found, _ := b.FindTaskByExternalRef("") // no-op; iterate manually
	_ = found
	var followUp *board.Task
	for i := range b.Tasks {
		if b.Tasks[i].Title == "Follow up on: ship it" {
			followUp = &b.Tasks[i]
		}
	}
	if followUp == nil {
		t.Fatal("expected follow-up task created by rule")
	}
	if followUp.Status != "backlog" {
		t.Errorf("follow-up status = %q, want backlog", followUp.Status)
	}
	if followUp.Priority != "low" {
		t.Errorf("follow-up priority = %q, want inherited low", followUp.Priority)
	}
}

func TestRuleChainLimitTerminates(t *testing.T) {
	b := setupRuleBoard(t)
	cfg := &config.Config{}
	registerHooksForTest(t, cfg)

	// Cyclic rules: claimed → review → claimed → ...
	b.Rules = []board.Rule{
		{On: "task.claimed", Then: board.RuleAction{Move: "review"}},
		{On: "task.review", Then: board.RuleAction{Move: "claimed"}},
	}
	task := b.AddTask("ping-pong", "medium", "")
	if err := b.MoveTaskBy(task.ID, "claimed", "test"); err != nil {
		t.Fatal(err)
	}
	// Reaching this line proves the depth guard stopped the cycle.
	// Deterministic outcome: 5 rule moves applied, last one to review.
	got, _ := b.FindTask(task.ID)
	if got.Status != "review" {
		t.Errorf("status = %q, want review after chain limit", got.Status)
	}
}

func TestFireEventSavesBoard(t *testing.T) {
	b := setupRuleBoard(t)
	cfg := &config.Config{}

	b.Rules = []board.Rule{{
		On:   "run.failed",
		If:   `run.exit_code != "0"`,
		Then: board.RuleAction{SetRole: "fixer"},
	}}
	task := b.AddTask("flaky", "high", "")
	if err := b.Save(); err != nil {
		t.Fatal(err)
	}
	got, _ := b.FindTask(task.ID)
	FireEvent(cfg, "run.failed", b, got, 1)

	// reload from disk — FireEvent must have persisted
	reloaded, err := board.Load(b.FilePath)
	if err != nil {
		t.Fatal(err)
	}
	got, _ = reloaded.FindTask(task.ID)
	if got == nil || got.Role != "fixer" {
		t.Errorf("persisted role = %v, want fixer", got)
	}
}

func TestCommentOnExternal(t *testing.T) {
	var calls []string
	orig := ghExec
	t.Cleanup(func() { ghExec = orig })
	ghExec = func(args ...string) ([]byte, error) {
		calls = append(calls, strings.Join(args, " "))
		return nil, nil
	}

	task := &board.Task{ExternalRef: "github:owner/repo#42"}
	commentOnExternal(task, "hello there")
	if len(calls) != 1 {
		t.Fatalf("expected 1 gh call, got %d", len(calls))
	}
	want := "issue comment 42 --repo owner/repo --body hello there"
	if calls[0] != want {
		t.Errorf("gh call = %q, want %q", calls[0], want)
	}

	// non-GitHub ref → no call
	commentOnExternal(&board.Task{ExternalRef: "jira:PROJ-1"}, "nope")
	commentOnExternal(&board.Task{}, "nope")
	if len(calls) != 1 {
		t.Errorf("expected no extra gh calls for non-github refs, got %v", calls[1:])
	}
}

func TestParseGitHubRef(t *testing.T) {
	cases := []struct {
		ref        string
		repo, num  string
		ok         bool
	}{
		{"github:owner/repo#42", "owner/repo", "42", true},
		{"github:a/b/c#7", "a/b/c", "7", true},
		{"jira:PROJ-1", "", "", false},
		{"github:owner/repo", "", "", false},
		{"github:#42", "", "", false},
		{"github:owner/repo#", "", "", false},
		{"", "", "", false},
	}
	for _, c := range cases {
		repo, num, ok := parseGitHubRef(c.ref)
		if repo != c.repo || num != c.num || ok != c.ok {
			t.Errorf("parseGitHubRef(%q) = (%q, %q, %v), want (%q, %q, %v)",
				c.ref, repo, num, ok, c.repo, c.num, c.ok)
		}
	}
}

func TestPostWebhook(t *testing.T) {
	type result struct {
		payload webhookPayload
		err     error
	}
	ch := make(chan result, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Content-Type") != "application/json" {
			ch <- result{err: fmt.Errorf("content-type = %q", r.Header.Get("Content-Type"))}
			return
		}
		var p webhookPayload
		ch <- result{err: json.NewDecoder(r.Body).Decode(&p), payload: p}
	}))
	defer srv.Close()

	b := &board.Board{Name: "test"}
	task := &board.Task{
		ID: "t1", Title: "the task", Status: "done",
		Role: "implement", ExternalURL: "https://example.com/1",
	}
	postWebhook(srv.URL, "task.done", b, task)

	res := <-ch
	if res.err != nil {
		t.Fatal(res.err)
	}
	p := res.payload
	if p.Event != "task.done" || p.Board != "test" {
		t.Errorf("payload event/board = %q/%q", p.Event, p.Board)
	}
	if p.Task.ID != "t1" || p.Task.Role != "implement" || p.Task.URL != "https://example.com/1" {
		t.Errorf("payload task = %+v", p.Task)
	}
	if p.At == "" {
		t.Error("payload missing timestamp")
	}
}

func TestRuleCommentAction(t *testing.T) {
	b := setupRuleBoard(t)
	cfg := &config.Config{}
	registerHooksForTest(t, cfg)

	var calls []string
	orig := ghExec
	t.Cleanup(func() { ghExec = orig })
	ghExec = func(args ...string) ([]byte, error) {
		calls = append(calls, strings.Join(args, " "))
		return nil, nil
	}

	b.Rules = []board.Rule{{
		On:   "task.review",
		Then: board.RuleAction{Comment: "Review requested for {task.title} ({event})"},
	}}
	task := b.AddTask("fix login", "high", "")
	got, _ := b.FindTask(task.ID)
	got.ExternalRef = "github:o/r#9"
	if err := b.MoveTaskBy(task.ID, "review", "test"); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 1 {
		t.Fatalf("expected 1 gh comment call, got %v", calls)
	}
	if !strings.Contains(calls[0], "--body Review requested for fix login (task.review)") {
		t.Errorf("comment body not expanded: %q", calls[0])
	}
}
