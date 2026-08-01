package harness

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"vibecockpit/internal/board"
	"vibecockpit/internal/config"
)

// maxWebhookBody caps inbound webhook payloads (GitHub's largest events
// stay well below this).
const maxWebhookBody = 1 << 20

// deliveryLogSize bounds the in-memory ring of recent deliveries.
const deliveryLogSize = 100

// Delivery records one processed webhook call for the status endpoint.
type Delivery struct {
	At     string `json:"at"`
	Name   string `json:"name"`
	Event  string `json:"event"`
	Status int    `json:"status"`
	Detail string `json:"detail,omitempty"`
}

// WebhookEvent is a structured external outcome emitted after a GitHub
// payload has been applied to a board task.
type WebhookEvent struct {
	Event       string `json:"event"`
	Action      string `json:"action,omitempty"`
	BoardName   string `json:"boardName"`
	TaskID      string `json:"taskId"`
	TaskTitle   string `json:"taskTitle,omitempty"`
	ExternalRef string `json:"externalRef,omitempty"`
	ExternalURL string `json:"externalUrl,omitempty"`
	Detail      string `json:"detail,omitempty"`
	Status      int    `json:"status"`
}

type WebhookObserver func(WebhookEvent)

// WebhookReceiver accepts inbound webhooks declared in config
// (webhooks:), verifies their HMAC signature, and routes events onto
// the configured board.
type WebhookReceiver struct {
	cfg *config.Config

	mu         sync.Mutex
	deliveries []Delivery // ring buffer, oldest first
	observer   WebhookObserver
}

func NewWebhookReceiver(cfg *config.Config) *WebhookReceiver {
	return &WebhookReceiver{cfg: cfg}
}

// SetEventObserver installs a synchronous observer for successfully applied
// external events. The receiver remains responsible for parsing and storage;
// observers only receive the normalized task outcome.
func (w *WebhookReceiver) SetEventObserver(observer WebhookObserver) {
	w.mu.Lock()
	w.observer = observer
	w.mu.Unlock()
}

func (w *WebhookReceiver) notify(event WebhookEvent) {
	w.mu.Lock()
	observer := w.observer
	w.mu.Unlock()
	if observer != nil {
		observer(event)
	}
}

// Deliveries returns the most recent deliveries, newest first.
func (w *WebhookReceiver) Deliveries() []Delivery {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := make([]Delivery, 0, len(w.deliveries))
	for i := len(w.deliveries) - 1; i >= 0; i-- {
		out = append(out, w.deliveries[i])
	}
	return out
}

func (w *WebhookReceiver) record(name, event string, status int, detail string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.deliveries = append(w.deliveries, Delivery{
		At:     time.Now().UTC().Format(time.RFC3339),
		Name:   name,
		Event:  event,
		Status: status,
		Detail: detail,
	})
	if len(w.deliveries) > deliveryLogSize {
		w.deliveries = w.deliveries[len(w.deliveries)-deliveryLogSize:]
	}
}

// Handle processes one POST /api/webhooks/{name} request. It returns
// the HTTP status and a short human-readable detail; the caller writes
// both to the response.
func (w *WebhookReceiver) Handle(name string, r *http.Request) (int, string) {
	var wc *config.WebhookConfig
	for i := range w.cfg.Webhooks {
		if w.cfg.Webhooks[i].Name == name {
			wc = &w.cfg.Webhooks[i]
			break
		}
	}
	event := r.Header.Get("X-GitHub-Event")
	if wc == nil {
		w.record(name, event, http.StatusNotFound, "no webhook configured with this name")
		return http.StatusNotFound, "unknown webhook"
	}

	limited := io.LimitReader(r.Body, maxWebhookBody+1)
	body, err := io.ReadAll(limited)
	if err != nil || len(body) > maxWebhookBody {
		w.record(name, event, http.StatusRequestEntityTooLarge, "body read failed")
		return http.StatusRequestEntityTooLarge, "body too large"
	}

	if wc.SecretEnv != "" {
		secret := os.Getenv(wc.SecretEnv)
		if secret == "" {
			w.record(name, event, http.StatusInternalServerError, "secret env "+wc.SecretEnv+" not set")
			return http.StatusInternalServerError, "webhook secret not configured"
		}
		if !ValidateSignature(secret, body, r.Header.Get("X-Hub-Signature-256")) {
			w.record(name, event, http.StatusUnauthorized, "bad signature")
			return http.StatusUnauthorized, "invalid signature"
		}
	}

	var status int
	var detail string
	switch wc.Source {
	case "github":
		status, detail = w.handleGitHub(wc, event, body)
	default:
		status, detail = http.StatusBadRequest, "unknown source "+wc.Source
	}
	w.record(name, event, status, detail)
	return status, detail
}

// ValidateSignature checks a GitHub-style X-Hub-Signature-256 header
// ("sha256=<hex>") against the body with a constant-time comparison.
func ValidateSignature(secret string, body []byte, sigHeader string) bool {
	if !strings.HasPrefix(sigHeader, "sha256=") {
		return false
	}
	got, err := hex.DecodeString(strings.TrimPrefix(sigHeader, "sha256="))
	if err != nil {
		return false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return hmac.Equal(got, mac.Sum(nil))
}

// --- GitHub event payloads (only the fields we route on) ---

type ghEventRepo struct {
	FullName string `json:"full_name"`
}

type ghEventIssue struct {
	Number int    `json:"number"`
	Title  string `json:"title"`
	Body   string `json:"body"`
	URL    string `json:"html_url"`
}

type ghIssuesEvent struct {
	Action string       `json:"action"`
	Issue  ghEventIssue `json:"issue"`
	Repo   ghEventRepo  `json:"repository"`
}

type ghPREvent struct {
	Action string `json:"action"`
	PR     struct {
		Number int    `json:"number"`
		Title  string `json:"title"`
		URL    string `json:"html_url"`
		Merged bool   `json:"merged"`
	} `json:"pull_request"`
	Repo ghEventRepo `json:"repository"`
}

type ghCheckSuiteEvent struct {
	Action string `json:"action"`
	Suite  struct {
		Conclusion string `json:"conclusion"`
		HeadSHA    string `json:"head_sha"`
		Branch     string `json:"head_branch"`
		URL        string `json:"html_url"`
		PRs        []struct {
			Number int `json:"number"`
		} `json:"pull_requests"`
	} `json:"check_suite"`
	Repo ghEventRepo `json:"repository"`
}

type ghIssueCommentEvent struct {
	Action  string       `json:"action"`
	Issue   ghEventIssue `json:"issue"`
	Comment struct {
		Body string `json:"body"`
		URL  string `json:"html_url"`
	} `json:"comment"`
	Repo ghEventRepo `json:"repository"`
}

// ghPRReviewCommentEvent covers pull_request_review_comment: the PR
// arrives in the same shape issues do, so both route through one
// mention handler.
type ghPRReviewCommentEvent struct {
	Action  string       `json:"action"`
	PR      ghEventIssue `json:"pull_request"`
	Comment struct {
		Body string `json:"body"`
		URL  string `json:"html_url"`
	} `json:"comment"`
	Repo ghEventRepo `json:"repository"`
}

func (w *WebhookReceiver) board(name string) (*board.Board, error) {
	boards, err := board.Discover(w.cfg.NewProjectDir)
	if err != nil {
		return nil, err
	}
	b := board.FindBoard(boards, name)
	if b == nil {
		return nil, fmt.Errorf("board %q not found", name)
	}
	return b, nil
}

func (w *WebhookReceiver) handleGitHub(wc *config.WebhookConfig, event string, body []byte) (int, string) {
	switch event {
	case "issues":
		var ev ghIssuesEvent
		if err := json.Unmarshal(body, &ev); err != nil {
			return http.StatusBadRequest, "invalid issues payload"
		}
		return w.upsertEvent(wc.Board, event, ev.Action, ev.Repo.FullName, ev.Issue.Number,
			ev.Issue.Title, ev.Issue.URL, ev.Issue.Body, ev.Action == "closed")
	case "pull_request":
		var ev ghPREvent
		if err := json.Unmarshal(body, &ev); err != nil {
			return http.StatusBadRequest, "invalid pull_request payload"
		}
		closed := ev.Action == "closed"
		return w.upsertEvent(wc.Board, event, ev.Action, ev.Repo.FullName, ev.PR.Number,
			ev.PR.Title, ev.PR.URL, "", closed)
	case "check_suite":
		var ev ghCheckSuiteEvent
		if err := json.Unmarshal(body, &ev); err != nil {
			return http.StatusBadRequest, "invalid check_suite payload"
		}
		if ev.Action != "completed" || ev.Suite.Conclusion != "failure" {
			return http.StatusOK, "ignored (not a failure)"
		}
		return w.createFixerTask(wc.Board, event, &ev)
	case "issue_comment":
		var ev ghIssueCommentEvent
		if err := json.Unmarshal(body, &ev); err != nil {
			return http.StatusBadRequest, "invalid issue_comment payload"
		}
		if ev.Action != "created" || !strings.Contains(ev.Comment.Body, "@vibecockpit") {
			return http.StatusOK, "ignored (no mention)"
		}
		return w.handleMention(wc.Board, event, ev.Repo.FullName, ev.Issue, ev.Comment.Body, ev.Comment.URL)
	case "pull_request_review_comment":
		var ev ghPRReviewCommentEvent
		if err := json.Unmarshal(body, &ev); err != nil {
			return http.StatusBadRequest, "invalid pull_request_review_comment payload"
		}
		if ev.Action != "created" || !strings.Contains(ev.Comment.Body, "@vibecockpit") {
			return http.StatusOK, "ignored (no mention)"
		}
		return w.handleMention(wc.Board, event, ev.Repo.FullName, ev.PR, ev.Comment.Body, ev.Comment.URL)
	case "ping":
		return http.StatusOK, "pong"
	default:
		return http.StatusOK, "ignored event " + event
	}
}

// upsertEvent mirrors an issues/pull_request event into the board and
// fires the rule engine for task creation/updates.
func (w *WebhookReceiver) upsertEvent(boardName, event, action, repo string, number int,
	title, url, bodyText string, closed bool) (int, string) {
	if repo == "" || number == 0 {
		return http.StatusBadRequest, "payload missing repo or number"
	}
	b, err := w.board(boardName)
	if err != nil {
		return http.StatusInternalServerError, err.Error()
	}
	// If the repo is monitored with a playbook, apply it to new tasks.
	var tmpl *config.TaskTemplate
	for _, rc := range w.cfg.GitHubSync {
		if rc.Repo == repo {
			tmpl = resolvePlaybook(w.cfg, rc.Playbook)
			break
		}
	}
	created := upsertExternal(b, ExternalRef(repo, number), title, url, bodyText, closed, false, tmpl)
	if err := b.Save(); err != nil {
		return http.StatusInternalServerError, "save board: " + err.Error()
	}
	t, _ := b.FindTaskByExternalRef(ExternalRef(repo, number))
	FireEvent(w.cfg, "webhook.received", b, t, 0)
	detail := fmt.Sprintf("updated task for %s#%d", repo, number)
	if created {
		detail = fmt.Sprintf("created task for %s#%d", repo, number)
	}
	w.notify(WebhookEvent{Event: event, Action: action, BoardName: boardName, TaskID: t.ID, TaskTitle: t.Title, ExternalRef: t.ExternalRef, ExternalURL: t.ExternalURL, Detail: detail, Status: http.StatusOK})
	return http.StatusOK, detail
}

// createFixerTask turns a failing check_suite into a claimed fixer
// task, deduped per failing commit.
func (w *WebhookReceiver) createFixerTask(boardName, event string, ev *ghCheckSuiteEvent) (int, string) {
	b, err := w.board(boardName)
	if err != nil {
		return http.StatusInternalServerError, err.Error()
	}
	repo := ev.Repo.FullName
	sha := ev.Suite.HeadSHA
	if len(sha) > 8 {
		sha = sha[:8]
	}
	ref := fmt.Sprintf("github-ci:%s@%s", repo, sha)
	if t, _ := b.FindTaskByExternalRef(ref); t != nil {
		return http.StatusOK, "fixer task already exists"
	}
	title := fmt.Sprintf("Fix CI failure on %s", ev.Suite.Branch)
	if len(ev.Suite.PRs) > 0 {
		title = fmt.Sprintf("Fix CI failure on PR #%d", ev.Suite.PRs[0].Number)
	}
	desc := fmt.Sprintf("check_suite failed on %s (branch %s, commit %s).\nRun: %s",
		repo, ev.Suite.Branch, sha, ev.Suite.URL)
	task := b.AddTask(title, "high", desc)
	t, _ := b.FindTask(task.ID)
	t.ExternalRef = ref
	t.ExternalURL = ev.Suite.URL
	t.Role = "fixer"
	t.RecordHistory("created", "webhook", "check_suite failure")
	_ = b.MoveTaskBy(t.ID, "claimed", "webhook")
	if err := b.Save(); err != nil {
		return http.StatusInternalServerError, "save board: " + err.Error()
	}
	FireEvent(w.cfg, "webhook.received", b, t, 0)
	detail := "created fixer task " + t.ID
	w.notify(WebhookEvent{Event: event, Action: ev.Action, BoardName: boardName, TaskID: t.ID, TaskTitle: t.Title, ExternalRef: t.ExternalRef, ExternalURL: t.ExternalURL, Detail: detail, Status: http.StatusOK})
	return http.StatusOK, detail
}

// handleMention reacts to "@vibecockpit" in an issue or PR comment:
// existing tasks get a note (done tasks are reclaimed), unknown items
// get a new task built from the comment. A "/playbook" token right
// after the mention applies that playbook, e.g.:
//
//	@vibecockpit /ci-fixer please look at this
func (w *WebhookReceiver) handleMention(boardName, event, repo string, item ghEventIssue,
	commentBody, commentURL string) (int, string) {
	b, err := w.board(boardName)
	if err != nil {
		return http.StatusInternalServerError, err.Error()
	}
	playbook, tmpl := w.mentionPlaybook(commentBody)
	ref := ExternalRef(repo, item.Number)
	if t, _ := b.FindTaskByExternalRef(ref); t != nil {
		t.RecordHistory("mention", "webhook", commentURL)
		if tmpl != nil {
			ApplyTemplate(t, *tmpl) // fills empty fields only
			t.RecordHistory("playbook", "webhook", playbook)
		}
		if t.Status == "done" {
			_ = b.MoveTaskBy(t.ID, "claimed", "webhook")
		}
	} else {
		desc := commentBody
		if len(desc) > maxExternalBody {
			desc = desc[:maxExternalBody]
		}
		task := b.AddTask(item.Title, "", desc)
		t, _ := b.FindTask(task.ID)
		t.ExternalRef = ref
		t.ExternalURL = item.URL
		if tmpl != nil {
			ApplyTemplate(t, *tmpl)
			t.RecordHistory("playbook", "webhook", playbook)
		} else if playbook != "" {
			t.RecordHistory("playbook-missing", "webhook", playbook)
		}
		t.RecordHistory("created", "webhook", "@vibecockpit mention")
		_ = b.MoveTaskBy(t.ID, "claimed", "webhook")
	}
	if err := b.Save(); err != nil {
		return http.StatusInternalServerError, "save board: " + err.Error()
	}
	t, _ := b.FindTaskByExternalRef(ref)
	FireEvent(w.cfg, "webhook.received", b, t, 0)
	detail := "handled mention"
	w.notify(WebhookEvent{Event: event, Action: "created", BoardName: boardName, TaskID: t.ID, TaskTitle: t.Title, ExternalRef: t.ExternalRef, ExternalURL: t.ExternalURL, Detail: detail, Status: http.StatusOK})
	return http.StatusOK, detail
}

// mentionPlaybook extracts an optional "/playbook" token directly
// after the @vibecockpit mention and resolves it against the
// configured templates. Returns ("", nil) when there is no token;
// (name, nil) when the token names an unknown playbook.
func (w *WebhookReceiver) mentionPlaybook(body string) (string, *config.TaskTemplate) {
	idx := strings.Index(body, "@vibecockpit")
	if idx < 0 {
		return "", nil
	}
	rest := strings.TrimSpace(body[idx+len("@vibecockpit"):])
	if !strings.HasPrefix(rest, "/") {
		return "", nil
	}
	name := strings.TrimPrefix(strings.Fields(rest)[0], "/")
	return name, resolvePlaybook(w.cfg, name)
}
