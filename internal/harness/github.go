// Package harness turns VibeCockpit into a local development harness:
// it syncs GitHub issues/PRs onto boards, auto-dispatches tasks to
// headless agents with role presets, evaluates transition rules, and
// handles inbound webhooks. Everything is stdlib-only; GitHub access
// shells out to the `gh` CLI so no SDK dependency is needed.
package harness

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"sync"
	"time"

	"vibecockpit/internal/board"
	"vibecockpit/internal/config"
)

// ghExec is the seam for tests to fake `gh` CLI invocations.
var ghExec = func(args ...string) ([]byte, error) {
	return exec.Command("gh", args...).Output()
}

// maxExternalBody caps issue/PR bodies stored on tasks.
const maxExternalBody = 4096

type ghIssue struct {
	Number int    `json:"number"`
	Title  string `json:"title"`
	Body   string `json:"body"`
	URL    string `json:"url"`
	State  string `json:"state"` // OPEN | CLOSED
}

type ghPR struct {
	Number int    `json:"number"`
	Title  string `json:"title"`
	URL    string `json:"url"`
	State  string `json:"state"` // OPEN | CLOSED | MERGED
}

// ExternalRef builds the dedup key for a GitHub issue or PR. Issues and
// PRs share one number namespace on GitHub, so a single format suffices.
func ExternalRef(repo string, number int) string {
	return fmt.Sprintf("github:%s#%d", repo, number)
}

// GitHubSync polls configured repos and mirrors their issues/PRs as
// board tasks. It only ever moves tasks forward (open → done when the
// issue closes); it never reopens or reorders tasks a human touched.
type GitHubSync struct {
	cfg     *config.Config
	stopCh  chan struct{}
	wg      sync.WaitGroup
	mu      sync.Mutex // serializes SyncAll passes
	lastRun map[string]time.Time

	statusMu     sync.Mutex
	lastErr      map[string]string
	lastCreated  map[string]int
}

func NewGitHubSync(cfg *config.Config) *GitHubSync {
	return &GitHubSync{
		cfg:         cfg,
		stopCh:      make(chan struct{}),
		lastRun:     make(map[string]time.Time),
		lastErr:     make(map[string]string),
		lastCreated: make(map[string]int),
	}
}

// RepoStatus is the runtime view of one monitored repo.
type RepoStatus struct {
	Repo         string `json:"repo"`
	Board        string `json:"board"`
	Label        string `json:"label,omitempty"`
	IntervalMin  int    `json:"intervalMinutes"`
	AutoDispatch bool   `json:"autoDispatch"`
	Playbook     string `json:"playbook,omitempty"`
	LastRun      string `json:"lastRun,omitempty"`
	LastError    string `json:"lastError,omitempty"`
	LastCreated  int    `json:"lastCreated"`
}

// Status reports every configured repo with its last sync outcome,
// so the UI can show what is being monitored and whether it works.
func (g *GitHubSync) Status() []RepoStatus {
	out := make([]RepoStatus, 0, len(g.cfg.GitHubSync))
	g.statusMu.Lock()
	defer g.statusMu.Unlock()
	for _, rc := range g.cfg.GitHubSync {
		st := RepoStatus{
			Repo:         rc.Repo,
			Board:        rc.Board,
			Label:        rc.Label,
			IntervalMin:  rc.IntervalMinutes,
			AutoDispatch: rc.AutoDispatch,
			Playbook:     rc.Playbook,
			LastCreated:  g.lastCreated[rc.Repo],
			LastError:    g.lastErr[rc.Repo],
		}
		if t, ok := g.lastRun[rc.Repo]; ok {
			st.LastRun = t.UTC().Format(time.RFC3339)
		}
		out = append(out, st)
	}
	return out
}

// Start launches the polling loop. It is a no-op when no repos are
// configured or the `gh` CLI is unavailable.
func (g *GitHubSync) Start() {
	if len(g.cfg.GitHubSync) == 0 {
		return
	}
	if _, err := exec.LookPath("gh"); err != nil {
		fmt.Fprintln(os.Stderr, "harness: gh CLI not found in PATH, GitHub sync disabled")
		return
	}
	g.wg.Add(1)
	go g.loop()
}

func (g *GitHubSync) Stop() {
	select {
	case <-g.stopCh:
	default:
		close(g.stopCh)
	}
	g.wg.Wait()
}

func (g *GitHubSync) loop() {
	defer g.wg.Done()
	// First pass right away so the board isn't empty until the first
	// interval elapses.
	g.SyncAll()
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-g.stopCh:
			return
		case now := <-ticker.C:
			for _, rc := range g.cfg.GitHubSync {
				interval := time.Duration(rc.IntervalMinutes) * time.Minute
				if interval <= 0 {
					interval = 15 * time.Minute
				}
				if now.Sub(g.lastRun[rc.Repo]) >= interval {
					g.syncRepoLogged(rc)
				}
			}
		}
	}
}

// SyncAll runs one sync pass over every configured repo. Errors are
// logged, not returned — one broken repo must not block the others.
func (g *GitHubSync) SyncAll() {
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, rc := range g.cfg.GitHubSync {
		g.syncRepoLogged(rc)
	}
}

func (g *GitHubSync) syncRepoLogged(rc config.GitHubSyncConfig) {
	g.lastRun[rc.Repo] = time.Now()
	created, err := g.syncRepo(rc)
	g.statusMu.Lock()
	if err != nil {
		g.lastErr[rc.Repo] = err.Error()
	} else {
		delete(g.lastErr, rc.Repo)
		g.lastCreated[rc.Repo] = created
	}
	g.statusMu.Unlock()
	if err != nil {
		fmt.Fprintf(os.Stderr, "harness: sync %s: %v\n", rc.Repo, err)
		return
	}
	if created > 0 {
		fmt.Fprintf(os.Stderr, "harness: synced %d new task(s) from %s\n", created, rc.Repo)
	}
}

func (g *GitHubSync) syncRepo(rc config.GitHubSyncConfig) (int, error) {
	boards, err := board.Discover(g.cfg.NewProjectDir)
	if err != nil {
		return 0, err
	}
	b := board.FindBoard(boards, rc.Board)
	if b == nil {
		return 0, fmt.Errorf("board %q not found", rc.Board)
	}

	issueArgs := []string{"issue", "list", "--repo", rc.Repo, "--state", "all",
		"--json", "number,title,body,url,state", "--limit", "100"}
	if rc.Label != "" {
		issueArgs = append(issueArgs, "--label", rc.Label)
	}
	issueOut, err := ghExec(issueArgs...)
	if err != nil {
		return 0, fmt.Errorf("gh issue list: %w", err)
	}
	var issues []ghIssue
	if err := json.Unmarshal(issueOut, &issues); err != nil {
		return 0, fmt.Errorf("parse issues: %w", err)
	}

	prOut, err := ghExec("pr", "list", "--repo", rc.Repo, "--state", "all",
		"--json", "number,title,url,state", "--limit", "50")
	if err != nil {
		return 0, fmt.Errorf("gh pr list: %w", err)
	}
	var prs []ghPR
	if err := json.Unmarshal(prOut, &prs); err != nil {
		return 0, fmt.Errorf("parse prs: %w", err)
	}

	created := 0
	dirty := false
	tmpl := resolvePlaybook(g.cfg, rc.Playbook)
	for _, is := range issues {
		if upsertExternal(b, ExternalRef(rc.Repo, is.Number), is.Title, is.URL,
			is.Body, is.State == "CLOSED", rc.AutoDispatch, tmpl) {
			created++
		}
		dirty = true
	}
	for _, pr := range prs {
		closed := pr.State == "CLOSED" || pr.State == "MERGED"
		if upsertExternal(b, ExternalRef(rc.Repo, pr.Number), pr.Title, pr.URL,
			"", closed, rc.AutoDispatch, tmpl) {
			created++
		}
		dirty = true
	}

	if dirty {
		if err := b.Save(); err != nil {
			return created, fmt.Errorf("save board: %w", err)
		}
	}
	return created, nil
}

// upsertExternal mirrors one external item into the board. Returns true
// when a new task was created. A non-nil template is applied to newly
// created tasks (the repo's configured playbook or a mention command).
func upsertExternal(b *board.Board, ref, title, url, body string, closed, autoDispatch bool, tmpl *config.TaskTemplate) bool {
	if t, _ := b.FindTaskByExternalRef(ref); t != nil {
		changed := false
		if t.Title != title && title != "" {
			t.Title = title
			changed = true
		}
		if closed && t.Status != "done" && t.Status != "archived" {
			_ = b.MoveTaskBy(t.ID, "done", "github-sync")
			changed = true
		}
		if changed {
			t.RecordHistory("synced", "github-sync", ref)
		}
		return false
	}

	// Don't import items that are already closed — they'd land on the
	// board just to be archived.
	if closed {
		return false
	}

	desc := body
	if desc == "" {
		desc = "Synced from " + url
	}
	if len(desc) > maxExternalBody {
		desc = desc[:maxExternalBody]
	}
	t := b.AddTask(title, "", desc)
	nt, _ := b.FindTask(t.ID)
	nt.ExternalRef = ref
	nt.ExternalURL = url
	if tmpl != nil {
		ApplyTemplate(nt, *tmpl)
	}
	if autoDispatch {
		_ = b.MoveTaskBy(nt.ID, "claimed", "github-sync")
	}
	nt.RecordHistory("synced", "github-sync", ref)
	return true
}
