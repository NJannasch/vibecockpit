package runner

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLastLogLine(t *testing.T) {
	dir := t.TempDir()
	log := filepath.Join(dir, "run.log")
	content := "starting up\nworking on it\n\x1b[32m✔ All tests passed\x1b[0m\n\n"
	if err := os.WriteFile(log, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}

	got := lastLogLine(log)
	if got != "✔ All tests passed" {
		t.Errorf("lastLogLine = %q", got)
	}
	if strings.Contains(got, "\x1b") {
		t.Error("ANSI codes not stripped")
	}
}

func TestLastLogLineSkipsNoise(t *testing.T) {
	dir := t.TempDir()
	log := filepath.Join(dir, "run.log")
	// last lines are pure spinner frames / punctuation → walk further up
	content := "real progress message\n⠋⠙⠹⠸\n---\n\n"
	if err := os.WriteFile(log, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
	if got := lastLogLine(log); got != "real progress message" {
		t.Errorf("lastLogLine = %q", got)
	}
}

func TestLastLogLineMissing(t *testing.T) {
	if got := lastLogLine(filepath.Join(t.TempDir(), "nope.log")); got != "" {
		t.Errorf("missing file: got %q", got)
	}
	empty := filepath.Join(t.TempDir(), "empty.log")
	if err := os.WriteFile(empty, nil, 0644); err != nil {
		t.Fatal(err)
	}
	if got := lastLogLine(empty); got != "" {
		t.Errorf("empty file: got %q", got)
	}
}

func TestLastLogLineTruncates(t *testing.T) {
	dir := t.TempDir()
	log := filepath.Join(dir, "run.log")
	long := strings.Repeat("x", 500) + " done"
	if err := os.WriteFile(log, []byte(long), 0644); err != nil {
		t.Fatal(err)
	}
	if got := lastLogLine(log); len(got) > 200 {
		t.Errorf("len = %d, want ≤ 200", len(got))
	}
}

func TestReviewStatusAndExcerpt(t *testing.T) {
	dir := t.TempDir()
	log := filepath.Join(dir, "review.log")
	if err := os.WriteFile(log, []byte("checking diff\nVERDICT: PASS - tests cover the change\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if !isReviewRole("critic") || !isReviewRole("security-reviewer") || isReviewRole("implement") {
		t.Fatal("review role detection is incorrect")
	}
	if got := reviewStatus("notes\nVERDICT: PASS - good", "critic"); got != "passed" {
		t.Errorf("reviewStatus pass = %q", got)
	}
	if got := reviewStatus("VERDICT: FAIL - missing test", "critic"); got != "failed" {
		t.Errorf("reviewStatus fail = %q", got)
	}
	if got := reviewStatus("VERDICT: PASS", "implement"); got != "completed" {
		t.Errorf("non-review status = %q", got)
	}
	if got := runLogExcerpt(log, 4096); !strings.Contains(got, "VERDICT: PASS") {
		t.Errorf("excerpt = %q", got)
	}
}
