package harness

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"vibecockpit/internal/board"
	"vibecockpit/internal/config"
	"vibecockpit/internal/runner"
)

// Dispatcher auto-claims tasks from the "claimed" column and runs them
// headless through the runner. It is opt-in: harness.max_concurrent must
// be > 0 in config. Cost capping uses the tasks' recorded cost for the
// current month across all boards.
type Dispatcher struct {
	cfg    *config.Config
	stopCh chan struct{}
	wg     sync.WaitGroup

	// runFn is the seam for tests; defaults to a headless runner.Run.
	runFn func(taskID, boardName string) error
	// activeFn reports currently running agent runs (test seam).
	activeFn func() []runner.AgentRun

	capPausedLogged bool
	slotsBusyLogged bool
}

func NewDispatcher(cfg *config.Config) *Dispatcher {
	d := &Dispatcher{
		cfg:      cfg,
		stopCh:   make(chan struct{}),
		activeFn: runner.GetRunningRuns,
	}
	d.runFn = func(taskID, boardName string) error {
		return runner.Run(cfg, runner.RunOpts{TaskID: taskID, BoardName: boardName, Headless: true})
	}
	return d
}

// Start launches the dispatch loop. No-op when max_concurrent is unset
// (auto-dispatch is opt-in — agents run with elevated permissions).
func (d *Dispatcher) Start() {
	if d.cfg.Harness.MaxConcurrent <= 0 {
		return
	}
	d.wg.Add(1)
	go d.loop()
}

func (d *Dispatcher) Stop() {
	select {
	case <-d.stopCh:
	default:
		close(d.stopCh)
	}
	d.wg.Wait()
}

func (d *Dispatcher) loop() {
	defer d.wg.Done()
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-d.stopCh:
			return
		case <-ticker.C:
			d.DispatchOnce()
		}
	}
}

// DispatchOnce runs one dispatch pass: fill free slots with the
// highest-priority claimed tasks. Errors are logged, not returned.
func (d *Dispatcher) DispatchOnce() {
	maxConc := d.cfg.Harness.MaxConcurrent
	if maxConc <= 0 {
		return
	}

	boards, err := board.Discover(d.cfg.NewProjectDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "harness: dispatch: %v\n", err)
		return
	}

	if d.cfg.Harness.CostCap > 0 {
		if spend := monthlySpend(boards); spend >= d.cfg.Harness.CostCap {
			if !d.capPausedLogged {
				fmt.Fprintf(os.Stderr, "harness: monthly cost cap reached ($%.2f >= $%.2f), dispatch paused\n",
					spend, d.cfg.Harness.CostCap)
				d.capPausedLogged = true
			}
			return
		}
		d.capPausedLogged = false
	}

	active := d.activeFn()
	activeIDs := make(map[string]bool, len(active))
	for _, r := range active {
		activeIDs[r.TaskID] = true
	}
	slots := maxConc - len(active)
	if slots <= 0 {
		if !d.slotsBusyLogged {
			fmt.Fprintf(os.Stderr, "harness: %d run(s) active, all %d slot(s) busy — dispatch idle\n", len(active), maxConc)
			d.slotsBusyLogged = true
		}
		return
	}
	d.slotsBusyLogged = false

	type candidate struct {
		board *board.Board
		task  *board.Task
	}
	var claimed []candidate
	for _, b := range boards {
		for i := range b.Tasks {
			t := &b.Tasks[i]
			if t.Status != "claimed" {
				continue
			}
			if activeIDs[t.ID] {
				continue
			}
			claimed = append(claimed, candidate{b, t})
		}
	}

	// Priority first (high > medium > low > none), then oldest.
	rank := func(p string) int {
		switch p {
		case "high":
			return 0
		case "medium":
			return 1
		case "low":
			return 2
		}
		return 3
	}
	for i := 0; i < len(claimed); i++ {
		for j := i + 1; j < len(claimed); j++ {
			a, c := claimed[i].task, claimed[j].task
			if rank(c.Priority) < rank(a.Priority) ||
				(rank(c.Priority) == rank(a.Priority) && c.CreatedAt < a.CreatedAt) {
				claimed[i], claimed[j] = claimed[j], claimed[i]
			}
		}
	}

	for _, cand := range claimed {
		if slots <= 0 {
			break
		}
		slots--
		fmt.Fprintf(os.Stderr, "harness: dispatching task %s from board %s\n", cand.task.ID, cand.board.Name)
		d.wg.Add(1)
		go func(taskID, boardName string) {
			defer d.wg.Done()
			if err := d.runFn(taskID, boardName); err != nil {
				fmt.Fprintf(os.Stderr, "harness: run %s: %v\n", taskID, err)
			}
		}(cand.task.ID, cand.board.Name)
	}
}

// monthlySpend sums recorded task costs for the current calendar month.
// DispatchStatus is the runtime view of the dispatch loop for the UI.
type DispatchStatus struct {
	Enabled       bool    `json:"enabled"`
	MaxConcurrent int     `json:"maxConcurrent"`
	CostCap       float64 `json:"costCap"`
	MonthlySpend  float64 `json:"monthlySpend"`
	ActiveRuns    int     `json:"activeRuns"`
}

// Status reports the dispatcher configuration and live spend, so the
// UI can show why tasks are (or aren't) being picked up.
func (d *Dispatcher) Status() DispatchStatus {
	st := DispatchStatus{
		Enabled:       d.cfg.Harness.MaxConcurrent > 0,
		MaxConcurrent: d.cfg.Harness.MaxConcurrent,
		CostCap:       d.cfg.Harness.CostCap,
		ActiveRuns:    len(d.activeFn()),
	}
	if boards, err := board.Discover(d.cfg.NewProjectDir); err == nil {
		st.MonthlySpend = monthlySpend(boards)
	}
	return st
}

func monthlySpend(boards []*board.Board) float64 {
	now := time.Now()
	monthStart := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	total := 0.0
	for _, b := range boards {
		for _, t := range b.Tasks {
			if t.Cost <= 0 || t.Completed == "" {
				continue
			}
			if completed, err := time.Parse(time.RFC3339, t.Completed); err == nil && completed.After(monthStart) {
				total += t.Cost
			}
		}
	}
	return total
}

// EnsureRoleFiles writes the built-in role prompts to
// ~/.config/vibecockpit/roles/ so users can discover and edit them.
// Existing files are left untouched.
func EnsureRoleFiles() error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	dir := filepath.Join(home, ".config", "vibecockpit", "roles")
	for name, prompt := range config.DefaultRolePrompts {
		path := filepath.Join(dir, name+".md")
		if _, err := os.Stat(path); err == nil {
			continue
		}
		if err := os.MkdirAll(dir, 0755); err != nil {
			return err
		}
		if err := os.WriteFile(path, []byte(prompt+"\n"), 0644); err != nil {
			return err
		}
	}
	return nil
}
