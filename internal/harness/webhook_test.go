package harness

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"vibecockpit/internal/board"
	"vibecockpit/internal/config"
)

func signBody(secret string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

func setupWebhook(t *testing.T, secretEnv string) (*WebhookReceiver, *board.Board) {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	b, err := board.CreateBoard("test", "/tmp/proj")
	if err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{
		Webhooks: []config.WebhookConfig{{
			Name:      "gh",
			Source:    "github",
			SecretEnv: secretEnv,
			Board:     "test",
		}},
	}
	return NewWebhookReceiver(cfg), b
}

// reloadBoard re-reads the board from disk — the webhook handler works
// on a freshly discovered instance, so test-held pointers go stale.
func reloadBoard(t *testing.T, b *board.Board) *board.Board {
	t.Helper()
	fresh, err := board.Load(b.FilePath)
	if err != nil {
		t.Fatal(err)
	}
	return fresh
}

func postEvent(t *testing.T, w *WebhookReceiver, name, event, secret, body string) (int, string) {
	t.Helper()
	r := httptest.NewRequest(http.MethodPost, "/api/webhooks/"+name, strings.NewReader(body))
	r.Header.Set("X-GitHub-Event", event)
	if secret != "" {
		r.Header.Set("X-Hub-Signature-256", signBody(secret, []byte(body)))
	}
	return w.Handle(name, r)
}

const issuesOpenedPayload = `{
  "action": "opened",
  "issue": {"number": 42, "title": "Bug in login", "body": "steps to repro", "html_url": "https://github.com/o/r/issues/42"},
  "repository": {"full_name": "o/r"}
}`

func TestValidateSignature(t *testing.T) {
	body := []byte(`{"hello":"world"}`)
	good := signBody("s3cret", body)
	if !ValidateSignature("s3cret", body, good) {
		t.Error("valid signature rejected")
	}
	if ValidateSignature("wrong", body, good) {
		t.Error("signature accepted with wrong secret")
	}
	if ValidateSignature("s3cret", []byte("tampered"), good) {
		t.Error("signature accepted for tampered body")
	}
	if ValidateSignature("s3cret", body, "sha1="+strings.TrimPrefix(good, "sha256=")) {
		t.Error("non-sha256 prefix accepted")
	}
	if ValidateSignature("s3cret", body, "sha256=nothex") {
		t.Error("invalid hex accepted")
	}
	if ValidateSignature("s3cret", body, "") {
		t.Error("empty signature accepted")
	}
}

func TestWebhookIssuesLifecycle(t *testing.T) {
	t.Setenv("WH_SECRET", "s3cret")
	w, b := setupWebhook(t, "WH_SECRET")

	status, detail := postEvent(t, w, "gh", "issues", "s3cret", issuesOpenedPayload)
	if status != http.StatusOK {
		t.Fatalf("status = %d (%s)", status, detail)
	}
	task, _ := reloadBoard(t, b).FindTaskByExternalRef("github:o/r#42")
	if task == nil {
		t.Fatal("task not created from issues event")
	}
	if task.Title != "Bug in login" || task.Status != "backlog" {
		t.Errorf("task = %+v", task)
	}

	closed := strings.Replace(issuesOpenedPayload, `"opened"`, `"closed"`, 1)
	status, detail = postEvent(t, w, "gh", "issues", "s3cret", closed)
	if status != http.StatusOK {
		t.Fatalf("status = %d (%s)", status, detail)
	}
	task, _ = reloadBoard(t, b).FindTaskByExternalRef("github:o/r#42")
	if task.Status != "done" {
		t.Errorf("status = %q, want done after close event", task.Status)
	}

	ds := w.Deliveries()
	if len(ds) != 2 || ds[0].Event != "issues" || ds[0].Status != 200 {
		t.Errorf("deliveries = %+v", ds)
	}
}

func TestWebhookIssuesEventAppliesRepoPlaybook(t *testing.T) {
	w, b := setupWebhook(t, "")
	w.cfg.GitHubSync = []config.GitHubSyncConfig{{Repo: "o/r", Board: "test", Playbook: "bug-triage"}}
	w.cfg.Templates = map[string]config.TaskTemplate{
		"bug-triage": {Role: "triage", Priority: "high"},
	}

	status, detail := postEvent(t, w, "gh", "issues", "", issuesOpenedPayload)
	if status != http.StatusOK {
		t.Fatalf("status = %d (%s)", status, detail)
	}
	task, _ := reloadBoard(t, b).FindTaskByExternalRef("github:o/r#42")
	if task == nil {
		t.Fatal("task not created from issues event")
	}
	if task.Role != "triage" || task.Priority != "high" {
		t.Errorf("role/priority = %q/%q, want from repo playbook", task.Role, task.Priority)
	}
}

func TestWebhookMentionAppliesPlaybook(t *testing.T) {
	w, b := setupWebhook(t, "")
	w.cfg.Templates = map[string]config.TaskTemplate{
		"ci-fixer": {Role: "fixer", Description: "Fix the failing CI:"},
	}
	payload := `{
	  "action": "created",
	  "issue": {"number": 5, "title": "Build broken", "html_url": "https://github.com/o/r/issues/5"},
	  "comment": {"body": "@vibecockpit /ci-fixer please handle this", "html_url": "https://github.com/o/r/issues/5#issuecomment-1"},
	  "repository": {"full_name": "o/r"}
	}`
	status, detail := postEvent(t, w, "gh", "issue_comment", "", payload)
	if status != http.StatusOK {
		t.Fatalf("status = %d (%s)", status, detail)
	}
	task, _ := reloadBoard(t, b).FindTaskByExternalRef("github:o/r#5")
	if task == nil {
		t.Fatal("mention did not create task")
	}
	if task.Role != "fixer" {
		t.Errorf("role = %q, want fixer from /ci-fixer", task.Role)
	}
	if !strings.HasPrefix(task.Description, "Fix the failing CI:") {
		t.Errorf("description = %q, want playbook prefix", task.Description)
	}

	// unknown playbook → plain task, noted in history
	unknown := strings.Replace(payload, "/ci-fixer", "/nope", 1)
	unknown = strings.Replace(unknown, `"number": 5`, `"number": 6`, 1)
	status, detail = postEvent(t, w, "gh", "issue_comment", "", unknown)
	if status != http.StatusOK {
		t.Fatalf("status = %d (%s)", status, detail)
	}
	task, _ = reloadBoard(t, b).FindTaskByExternalRef("github:o/r#6")
	if task == nil || task.Role != "" {
		t.Errorf("unknown playbook: task = %+v, want plain task", task)
	}
}

func TestWebhookBadSignature(t *testing.T) {
	t.Setenv("WH_SECRET", "s3cret")
	w, _ := setupWebhook(t, "WH_SECRET")

	status, _ := postEvent(t, w, "gh", "issues", "wrong-secret", issuesOpenedPayload)
	if status != http.StatusUnauthorized {
		t.Errorf("status = %d, want 401", status)
	}

	// missing env var → 500
	w2, _ := setupWebhook(t, "WH_SECRET_UNSET")
	status, _ = postEvent(t, w2, "gh", "issues", "s3cret", issuesOpenedPayload)
	if status != http.StatusInternalServerError {
		t.Errorf("status = %d, want 500 for missing secret env", status)
	}
}

func TestWebhookUnknownName(t *testing.T) {
	w, _ := setupWebhook(t, "")
	status, _ := postEvent(t, w, "nope", "issues", "", issuesOpenedPayload)
	if status != http.StatusNotFound {
		t.Errorf("status = %d, want 404", status)
	}
}

func TestWebhookCheckSuiteFailure(t *testing.T) {
	w, b := setupWebhook(t, "")
	payload := `{
	  "action": "completed",
	  "check_suite": {
	    "conclusion": "failure",
	    "head_sha": "deadbeefcafe1234",
	    "head_branch": "main",
	    "html_url": "https://github.com/o/r/actions/runs/1",
	    "pull_requests": [{"number": 7}]
	  },
	  "repository": {"full_name": "o/r"}
	}`
	status, detail := postEvent(t, w, "gh", "check_suite", "", payload)
	if status != http.StatusOK {
		t.Fatalf("status = %d (%s)", status, detail)
	}
	task, _ := reloadBoard(t, b).FindTaskByExternalRef("github-ci:o/r@deadbeef")
	if task == nil {
		t.Fatal("fixer task not created")
	}
	if task.Role != "fixer" || task.Status != "claimed" {
		t.Errorf("task role/status = %q/%q", task.Role, task.Status)
	}
	if !strings.Contains(task.Title, "PR #7") {
		t.Errorf("title = %q, want PR reference", task.Title)
	}

	// second delivery of the same failing commit → dedup, no new task
	n := len(reloadBoard(t, b).Tasks)
	status, detail = postEvent(t, w, "gh", "check_suite", "", payload)
	if status != http.StatusOK || len(reloadBoard(t, b).Tasks) != n {
		t.Errorf("redelivery created duplicate: %d (%s)", status, detail)
	}

	// success conclusion → ignored
	ok := strings.Replace(payload, `"failure"`, `"success"`, 1)
	status, detail = postEvent(t, w, "gh", "check_suite", "", ok)
	if status != http.StatusOK || !strings.Contains(detail, "ignored") {
		t.Errorf("success conclusion: %d (%s)", status, detail)
	}
}

func TestWebhookIssueCommentMention(t *testing.T) {
	w, b := setupWebhook(t, "")
	payload := `{
	  "action": "created",
	  "issue": {"number": 5, "title": "Feature request", "html_url": "https://github.com/o/r/issues/5"},
	  "comment": {"body": "@vibecockpit please implement this", "html_url": "https://github.com/o/r/issues/5#issuecomment-1"},
	  "repository": {"full_name": "o/r"}
	}`
	status, detail := postEvent(t, w, "gh", "issue_comment", "", payload)
	if status != http.StatusOK {
		t.Fatalf("status = %d (%s)", status, detail)
	}
	task, _ := reloadBoard(t, b).FindTaskByExternalRef("github:o/r#5")
	if task == nil {
		t.Fatal("mention did not create task")
	}
	if task.Status != "claimed" {
		t.Errorf("status = %q, want claimed", task.Status)
	}

	// comment without mention → ignored
	plain := strings.Replace(payload, "@vibecockpit please implement this", "nice idea", 1)
	status, detail = postEvent(t, w, "gh", "issue_comment", "", plain)
	if status != http.StatusOK || !strings.Contains(detail, "ignored") {
		t.Errorf("plain comment: %d (%s)", status, detail)
	}
}

func TestWebhookPRReviewCommentMention(t *testing.T) {
	w, b := setupWebhook(t, "")
	payload := `{
	  "action": "created",
	  "pull_request": {"number": 7, "title": "Add feature X", "html_url": "https://github.com/o/r/pull/7"},
	  "comment": {"body": "@vibecockpit address this review", "html_url": "https://github.com/o/r/pull/7#discussion_r1"},
	  "repository": {"full_name": "o/r"}
	}`
	status, detail := postEvent(t, w, "gh", "pull_request_review_comment", "", payload)
	if status != http.StatusOK {
		t.Fatalf("status = %d (%s)", status, detail)
	}
	task, _ := reloadBoard(t, b).FindTaskByExternalRef("github:o/r#7")
	if task == nil {
		t.Fatal("PR review mention did not create task")
	}
	if task.Status != "claimed" || task.Title != "Add feature X" {
		t.Errorf("task = %+v", task)
	}

	// review comment without mention → ignored
	plain := strings.Replace(payload, "@vibecockpit address this review", "lgtm", 1)
	status, detail = postEvent(t, w, "gh", "pull_request_review_comment", "", plain)
	if status != http.StatusOK || !strings.Contains(detail, "ignored") {
		t.Errorf("plain review comment: %d (%s)", status, detail)
	}
}

func TestWebhookMentionReclaimsDoneTask(t *testing.T) {
	w, b := setupWebhook(t, "")
	task := b.AddTask("existing", "medium", "")
	tk, _ := b.FindTask(task.ID)
	tk.ExternalRef = "github:o/r#9"
	_ = b.MoveTaskBy(task.ID, "done", "test")
	if err := b.Save(); err != nil {
		t.Fatal(err)
	}

	payload := `{
	  "action": "created",
	  "issue": {"number": 9, "title": "existing", "html_url": "https://github.com/o/r/issues/9"},
	  "comment": {"body": "@vibecockpit take another look", "html_url": "https://github.com/o/r/issues/9#issuecomment-2"},
	  "repository": {"full_name": "o/r"}
	}`
	status, detail := postEvent(t, w, "gh", "issue_comment", "", payload)
	if status != http.StatusOK {
		t.Fatalf("status = %d (%s)", status, detail)
	}
	fresh := reloadBoard(t, b)
	tk, _ = fresh.FindTask(task.ID)
	if tk.Status != "claimed" {
		t.Errorf("status = %q, want reclaimed", tk.Status)
	}
	if len(fresh.Tasks) != 1 {
		t.Errorf("mention created duplicate task: %d tasks", len(fresh.Tasks))
	}
}

func TestWebhookPingAndUnknownEvents(t *testing.T) {
	w, _ := setupWebhook(t, "")
	if status, detail := postEvent(t, w, "gh", "ping", "", `{}`); status != http.StatusOK || detail != "pong" {
		t.Errorf("ping: %d (%s)", status, detail)
	}
	if status, detail := postEvent(t, w, "gh", "star", "", `{}`); status != http.StatusOK {
		t.Errorf("unknown event should be 200-ignored: %d (%s)", status, detail)
	}
}

func TestDeliveryRingBuffer(t *testing.T) {
	w, _ := setupWebhook(t, "")
	for i := 0; i < deliveryLogSize+10; i++ {
		w.record("gh", "issues", 200, fmt.Sprintf("d%d", i))
	}
	ds := w.Deliveries()
	if len(ds) != deliveryLogSize {
		t.Fatalf("deliveries = %d, want %d", len(ds), deliveryLogSize)
	}
	// newest first: last recorded is d109
	if ds[0].Detail != fmt.Sprintf("d%d", deliveryLogSize+9) {
		t.Errorf("newest delivery = %q", ds[0].Detail)
	}
}

func TestWebhookObserverReceivesNormalizedOutcome(t *testing.T) {
	w, b := setupWebhook(t, "")
	var got WebhookEvent
	w.SetEventObserver(func(event WebhookEvent) { got = event })
	status, detail := postEvent(t, w, "gh", "issues", "", issuesOpenedPayload)
	if status != http.StatusOK {
		t.Fatalf("status = %d (%s)", status, detail)
	}
	if got.Event != "issues" || got.Action != "opened" || got.BoardName != "test" || got.ExternalRef != "github:o/r#42" || got.TaskID == "" {
		t.Fatalf("observer event = %+v", got)
	}
	if got.ExternalURL != "https://github.com/o/r/issues/42" || got.Status != http.StatusOK {
		t.Fatalf("observer links/status = %+v", got)
	}
	if task, _ := reloadBoard(t, b).FindTaskByExternalRef(got.ExternalRef); task == nil || task.ID != got.TaskID {
		t.Fatalf("observer task %q not present", got.TaskID)
	}
}
