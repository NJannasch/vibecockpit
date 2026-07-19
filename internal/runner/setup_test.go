package runner

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"vibecockpit/internal/board"
)

func TestRunSetupScriptMissing(t *testing.T) {
	b := &board.Board{}
	out, err := runSetupScript(b, nil, t.TempDir(), t.TempDir(), filepath.Join(t.TempDir(), "run.log"))
	if err != nil || out != "" {
		t.Errorf("missing script should be a no-op, got out=%q err=%v", out, err)
	}
}

func TestRunSetupScriptSuccess(t *testing.T) {
	project := t.TempDir()
	work := t.TempDir()
	logPath := filepath.Join(t.TempDir(), "run.log")

	if err := os.MkdirAll(filepath.Join(project, ".vibecockpit"), 0755); err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/bash\necho hello-setup\n touch \"$VIBECOCKPIT_TASK_DIR/marker\"\n"
	if err := os.WriteFile(filepath.Join(project, ".vibecockpit", "setup.sh"), []byte(script), 0755); err != nil {
		t.Fatal(err)
	}

	out, err := runSetupScript(&board.Board{}, nil, project, work, logPath)
	if err != nil || out != "" {
		t.Fatalf("out=%q err=%v", out, err)
	}
	if _, err := os.Stat(filepath.Join(work, "marker")); err != nil {
		t.Error("script did not run with workDir as VIBECOCKPIT_TASK_DIR")
	}
	log, _ := os.ReadFile(logPath)
	if !strings.Contains(string(log), "hello-setup") {
		t.Errorf("run log missing setup output:\n%s", log)
	}
}

func TestRunSetupScriptBoardOverride(t *testing.T) {
	project := t.TempDir()
	work := t.TempDir()
	logPath := filepath.Join(t.TempDir(), "run.log")

	script := "#!/bin/bash\necho custom > \"$VIBECOCKPIT_TASK_DIR/custom-marker\"\n"
	if err := os.WriteFile(filepath.Join(project, "bootstrap.sh"), []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	b := &board.Board{Setup: "bootstrap.sh"}

	if _, err := runSetupScript(b, nil, project, work, logPath); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(work, "custom-marker")); err != nil {
		t.Error("board setup: override not honored")
	}
}

func TestRunSetupScriptFailure(t *testing.T) {
	project := t.TempDir()
	logPath := filepath.Join(t.TempDir(), "run.log")

	if err := os.MkdirAll(filepath.Join(project, ".vibecockpit"), 0755); err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/bash\necho partial-output\nexit 3\n"
	if err := os.WriteFile(filepath.Join(project, ".vibecockpit", "setup.sh"), []byte(script), 0755); err != nil {
		t.Fatal(err)
	}

	out, err := runSetupScript(&board.Board{}, nil, project, t.TempDir(), logPath)
	if err == nil {
		t.Fatal("expected error for failing script")
	}
	if !strings.Contains(out, "partial-output") {
		t.Errorf("failure output = %q, want script stdout", out)
	}
	log, _ := os.ReadFile(logPath)
	if !strings.Contains(string(log), "partial-output") {
		t.Errorf("run log missing failure output:\n%s", log)
	}
}

func TestRunSetupScriptTimeout(t *testing.T) {
	orig := setupTimeout
	t.Cleanup(func() { setupTimeout = orig })
	setupTimeout = 200 * time.Millisecond

	project := t.TempDir()
	logPath := filepath.Join(t.TempDir(), "run.log")
	if err := os.MkdirAll(filepath.Join(project, ".vibecockpit"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, ".vibecockpit", "setup.sh"),
		[]byte("#!/bin/bash\nsleep 30\n"), 0755); err != nil {
		t.Fatal(err)
	}

	start := time.Now()
	_, err := runSetupScript(&board.Board{}, nil, project, t.TempDir(), logPath)
	if err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("err = %v, want timeout", err)
	}
	// 200ms timeout + 2s WaitDelay for orphaned pipes — must be far
	// below the script's own 30s sleep.
	if time.Since(start) > 10*time.Second {
		t.Error("timeout not enforced promptly")
	}
}
