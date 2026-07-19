package harness

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"vibecockpit/internal/board"
	"vibecockpit/internal/config"
)

// maxRuleChain bounds chained transitions (rule moves that fire more
// rules) so a cyclic ruleset can't loop forever.
const maxRuleChain = 5

var ruleDepth struct {
	sync.Mutex
	n int
}

// RegisterHooks wires rule evaluation into board status changes. Call
// once at startup (web server, or main for CLI runs).
func RegisterHooks(cfg *config.Config) {
	board.OnMove = func(b *board.Board, t *board.Task, _, to string) {
		fire(cfg, "task."+to, b, t, 0)
	}
}

// FireEvent raises a rule event directly (e.g. from the webhook
// handler) and persists the board afterwards.
func FireEvent(cfg *config.Config, event string, b *board.Board, t *board.Task, exitCode int) {
	fire(cfg, event, b, t, exitCode)
	_ = b.Save()
}

func fire(cfg *config.Config, event string, b *board.Board, t *board.Task, exitCode int) {
	if t == nil || len(b.Rules) == 0 {
		return
	}
	ruleDepth.Lock()
	if ruleDepth.n >= maxRuleChain {
		ruleDepth.Unlock()
		fmt.Fprintf(os.Stderr, "harness: rule chain limit (%d) reached, skipping %s\n", maxRuleChain, event)
		return
	}
	ruleDepth.n++
	ruleDepth.Unlock()
	defer func() {
		ruleDepth.Lock()
		ruleDepth.n--
		ruleDepth.Unlock()
	}()

	for _, r := range b.Rules {
		if r.On != event {
			continue
		}
		if !evalCondition(r.If, b, t, exitCode) {
			continue
		}
		applyRuleAction(cfg, r.Then, event, b, t)
	}
}

func applyRuleAction(cfg *config.Config, a board.RuleAction, event string, b *board.Board, t *board.Task) {
	if a.SetRole != "" {
		t.Role = a.SetRole
		t.RecordHistory("role", "harness-rule", a.SetRole)
	}
	if a.Comment != "" {
		text := expandPlaceholders(a.Comment, event, t)
		commentOnExternal(t, text)
		t.RecordHistory("comment", "harness-rule", text)
	}
	if a.CreateTask != "" {
		nt := b.AddTask(expandPlaceholders(a.CreateTask, event, t), t.Priority, "")
		if ntt, _ := b.FindTask(nt.ID); ntt != nil {
			ntt.RecordHistory("created-by-rule", "harness-rule", "from "+t.ID)
		}
	}
	if a.Move != "" {
		if err := b.MoveTaskBy(t.ID, a.Move, "harness-rule"); err != nil {
			fmt.Fprintf(os.Stderr, "harness: rule move: %v\n", err)
		}
	}
	if a.WebhookOut != "" {
		go postWebhook(a.WebhookOut, event, b, t)
	}
	_ = cfg // reserved for future actions needing config
}

// evalCondition evaluates a rule condition: "&&"-joined terms of
// field == "value", field != "value", or a bare truthy field.
func evalCondition(cond string, b *board.Board, t *board.Task, exitCode int) bool {
	cond = strings.TrimSpace(cond)
	if cond == "" {
		return true
	}
	for _, term := range strings.Split(cond, "&&") {
		if !evalTerm(strings.TrimSpace(term), b, t, exitCode) {
			return false
		}
	}
	return true
}

func evalTerm(term string, b *board.Board, t *board.Task, exitCode int) bool {
	for _, op := range []string{"==", "!="} {
		if idx := strings.Index(term, op); idx > 0 {
			left := strings.TrimSpace(term[:idx])
			right := strings.Trim(strings.TrimSpace(term[idx+len(op):]), `"`)
			got := fieldValue(left, b, t, exitCode)
			if op == "==" {
				return got == right
			}
			return got != right
		}
	}
	v := fieldValue(term, b, t, exitCode)
	return v != "" && v != "false" && v != "0"
}

func fieldValue(name string, b *board.Board, t *board.Task, exitCode int) string {
	switch name {
	case "task.id":
		return t.ID
	case "task.title":
		return t.Title
	case "task.role":
		return t.Role
	case "task.status":
		return t.Status
	case "task.priority":
		return t.Priority
	case "task.external_ref":
		return t.ExternalRef
	case "board.auto_review":
		return strconv.FormatBool(b.AutoReview)
	case "run.exit_code":
		return strconv.Itoa(exitCode)
	}
	return ""
}

func expandPlaceholders(s, event string, t *board.Task) string {
	r := strings.NewReplacer(
		"{task.id}", t.ID,
		"{task.title}", t.Title,
		"{task.role}", t.Role,
		"{event}", event,
	)
	return r.Replace(s)
}

// commentOnExternal posts a comment to the GitHub issue/PR backing the
// task, if any. Best-effort: failures only go to stderr.
func commentOnExternal(t *board.Task, text string) {
	repo, number, ok := parseGitHubRef(t.ExternalRef)
	if !ok {
		return
	}
	if _, err := ghExec("issue", "comment", number, "--repo", repo, "--body", text); err != nil {
		fmt.Fprintf(os.Stderr, "harness: gh comment on %s: %v\n", t.ExternalRef, err)
	}
}

// parseGitHubRef splits "github:owner/repo#42" into its parts.
func parseGitHubRef(ref string) (repo, number string, ok bool) {
	if !strings.HasPrefix(ref, "github:") {
		return "", "", false
	}
	rest := strings.TrimPrefix(ref, "github:")
	idx := strings.LastIndex(rest, "#")
	if idx <= 0 || idx == len(rest)-1 {
		return "", "", false
	}
	return rest[:idx], rest[idx+1:], true
}

type webhookPayload struct {
	Event string          `json:"event"`
	Board string          `json:"board"`
	Task  webhookTaskView `json:"task"`
	At    string          `json:"at"`
}

type webhookTaskView struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Status string `json:"status"`
	Role   string `json:"role,omitempty"`
	URL    string `json:"url,omitempty"`
}

// postWebhook delivers a JSON notification to an outbound URL (ntfy,
// Slack-compatible endpoints, ...). Fire-and-forget with a short timeout.
func postWebhook(url, event string, b *board.Board, t *board.Task) {
	payload := webhookPayload{
		Event: event,
		Board: b.Name,
		Task: webhookTaskView{
			ID: t.ID, Title: t.Title, Status: t.Status, Role: t.Role, URL: t.ExternalURL,
		},
		At: time.Now().UTC().Format(time.RFC3339),
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return
	}
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Post(url, "application/json", bytes.NewReader(body))
	if err != nil {
		fmt.Fprintf(os.Stderr, "harness: webhook_out %s: %v\n", url, err)
		return
	}
	_ = resp.Body.Close()
}
