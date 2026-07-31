package harness

import (
	"os"
	"sync"
	"testing"
	"time"

	"vibecockpit/internal/board"
	"vibecockpit/internal/config"
	"vibecockpit/internal/runner"
)

func setupDispatchBoard(t *testing.T) (*config.Config, *board.Board) {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	b, err := board.CreateBoard("test", "/tmp/proj")
	if err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{}
	return cfg, b
}

func recordRuns(d *Dispatcher) (*sync.Mutex, *[]string) {
	var mu sync.Mutex
	var ran []string
	d.runFn = func(taskID, boardName string) error {
		mu.Lock()
		ran = append(ran, taskID)
		mu.Unlock()
		return nil
	}
	return &mu, &ran
}

func TestDispatchDisabledByDefault(t *testing.T) {
	cfg, b := setupDispatchBoard(t)
	b.AddTask("do something", "high", "")
	t2, _ := b.FindTask(b.Tasks[0].ID)
	_ = b.MoveTask(t2.ID, "claimed")
	if err := b.Save(); err != nil {
		t.Fatal(err)
	}

	d := NewDispatcher(cfg) // MaxConcurrent unset → 0 → disabled
	mu, ran := recordRuns(d)
	d.DispatchOnce()
	d.wg.Wait()

	mu.Lock()
	defer mu.Unlock()
	if len(*ran) != 0 {
		t.Errorf("dispatched %v with max_concurrent=0", *ran)
	}
}

func TestDispatchClaimedTasks(t *testing.T) {
	cfg, b := setupDispatchBoard(t)
	cfg.Harness.MaxConcurrent = 2

	t1 := b.AddTask("low prio", "low", "")
	t2 := b.AddTask("high prio", "high", "")
	t3 := b.AddTask("mid prio", "medium", "")
	for _, id := range []string{t1.ID, t2.ID, t3.ID} {
		if err := b.MoveTask(id, "claimed"); err != nil {
			t.Fatal(err)
		}
	}
	if err := b.Save(); err != nil {
		t.Fatal(err)
	}

	d := NewDispatcher(cfg)
	d.activeFn = func() []runner.AgentRun { return nil }
	mu, ran := recordRuns(d)
	d.DispatchOnce()
	d.wg.Wait()

	// Two slots, three claimed tasks: high+medium win, low loses. Order
	// within the run set is not meaningful (goroutines race).
	mu.Lock()
	defer mu.Unlock()
	if len(*ran) != 2 {
		t.Fatalf("expected 2 dispatched (slots), got %v", *ran)
	}
	got := map[string]bool{}
	for _, id := range *ran {
		got[id] = true
	}
	if !got[t2.ID] || !got[t3.ID] {
		t.Errorf("expected high+medium prio tasks dispatched, got %v", *ran)
	}
	if got[t1.ID] {
		t.Errorf("low prio task %s should not have been dispatched", t1.ID)
	}
}

func TestDispatchSkipsActiveAndNonClaimed(t *testing.T) {
	cfg, b := setupDispatchBoard(t)
	cfg.Harness.MaxConcurrent = 3

	active := b.AddTask("already running", "high", "")
	idle := b.AddTask("still backlog", "high", "")
	if err := b.MoveTask(active.ID, "claimed"); err != nil {
		t.Fatal(err)
	}
	// idle stays in backlog
	if err := b.Save(); err != nil {
		t.Fatal(err)
	}

	d := NewDispatcher(cfg)
	d.activeFn = func() []runner.AgentRun {
		return []runner.AgentRun{{TaskID: active.ID, Status: "running"}}
	}
	mu, ran := recordRuns(d)
	d.DispatchOnce()
	d.wg.Wait()

	mu.Lock()
	defer mu.Unlock()
	if len(*ran) != 0 {
		t.Errorf("dispatched %v; active task and backlog task should be skipped (idle: %s)", *ran, idle.ID)
	}
}

func TestDispatchCostCap(t *testing.T) {
	cfg, b := setupDispatchBoard(t)
	cfg.Harness.MaxConcurrent = 1
	cfg.Harness.CostCap = 5.0

	// An expensive task completed this month spends the budget.
	done := b.AddTask("expensive", "", "")
	doneT, _ := b.FindTask(done.ID)
	doneT.Cost = 6.0
	doneT.Completed = time.Now().UTC().Format(time.RFC3339)

	cheap := b.AddTask("cheap", "high", "")
	if err := b.MoveTask(cheap.ID, "claimed"); err != nil {
		t.Fatal(err)
	}
	if err := b.Save(); err != nil {
		t.Fatal(err)
	}

	d := NewDispatcher(cfg)
	d.activeFn = func() []runner.AgentRun { return nil }
	mu, ran := recordRuns(d)
	d.DispatchOnce()
	d.wg.Wait()

	mu.Lock()
	defer mu.Unlock()
	if len(*ran) != 0 {
		t.Errorf("dispatched %v despite cost cap", *ran)
	}
	if !d.capPausedLogged {
		t.Error("expected capPausedLogged to be set")
	}
}

func TestMonthlySpend(t *testing.T) {
	now := time.Now().UTC()
	thisMonth := now.Format(time.RFC3339)
	// An hour before the 1st of this month — always in the previous
	// month (AddDate(0, -1, 0) overflows on the 29th–31st).
	lastMonth := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC).Add(-time.Hour).Format(time.RFC3339)

	b := &board.Board{Tasks: []board.Task{
		{ID: "a", Cost: 3.0, Completed: thisMonth},
		{ID: "b", Cost: 2.0, Completed: lastMonth},
		{ID: "c", Cost: 1.5}, // not completed
	}}
	if got := monthlySpend([]*board.Board{b}); got != 3.0 {
		t.Errorf("monthlySpend = %.2f, want 3.00", got)
	}
}

func TestEnsureRoleFiles(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	if err := EnsureRoleFiles(); err != nil {
		t.Fatal(err)
	}
	for role := range config.DefaultRolePrompts {
		if _, err := os.Stat(home + "/.config/vibecockpit/roles/" + role + ".md"); err != nil {
			t.Errorf("role file missing for %s: %v", role, err)
		}
	}
	// Second call must not fail or clobber.
	if err := EnsureRoleFiles(); err != nil {
		t.Fatal(err)
	}
}
