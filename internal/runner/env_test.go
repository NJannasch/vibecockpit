package runner

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"vibecockpit/internal/board"
)

func writeEnvFile(t *testing.T, dir, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, ".vibecockpit"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".vibecockpit", "env"), []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
}

func envValue(env []string, key string) (string, bool) {
	prefix := key + "="
	for _, e := range env {
		if strings.HasPrefix(e, prefix) {
			return strings.TrimPrefix(e, prefix), true
		}
	}
	return "", false
}

func TestLoadEnvFile(t *testing.T) {
	dir := t.TempDir()
	writeEnvFile(t, dir, `
# a comment
GITHUB_TOKEN=ghp_abc
export NPM_TOKEN=npm_xyz

no-equals-line
EMPTY=
`)
	entries := loadEnvFile(dir)
	if len(entries) != 3 {
		t.Fatalf("entries = %v", entries)
	}
	got := map[string]string{}
	for _, e := range entries {
		k, v, _ := strings.Cut(e, "=")
		got[k] = v
	}
	if got["GITHUB_TOKEN"] != "ghp_abc" || got["NPM_TOKEN"] != "npm_xyz" {
		t.Errorf("parsed = %v", got)
	}
	if v, ok := got["EMPTY"]; !ok || v != "" {
		t.Errorf("empty value should be kept, got %q", v)
	}

	if loadEnvFile(t.TempDir()) != nil {
		t.Error("missing file should return nil")
	}
}

func TestMergeRunEnv(t *testing.T) {
	dir := t.TempDir()
	writeEnvFile(t, dir, "FILE_VAR=from-file\nSHARED=file-wins\n")

	t.Setenv("PASS_VAR", "from-process")
	t.Setenv("SHARED", "from-process")

	b := &board.Board{Env: []string{"PASS_VAR", "SHARED", "MISSING_VAR"}}
	base := []string{"PATH=/bin", "SHARED=inherited", "OLD=keep"}

	out := mergeRunEnv(base, b, []string{"ROLE_VAR"}, dir)

	if v, _ := envValue(out, "FILE_VAR"); v != "from-file" {
		t.Errorf("FILE_VAR = %q", v)
	}
	if v, _ := envValue(out, "PASS_VAR"); v != "from-process" {
		t.Errorf("PASS_VAR = %q", v)
	}
	if v, _ := envValue(out, "SHARED"); v != "file-wins" {
		t.Errorf("SHARED = %q, want env file to win", v)
	}
	if v, _ := envValue(out, "OLD"); v != "keep" {
		t.Errorf("OLD = %q", v)
	}
	if _, ok := envValue(out, "MISSING_VAR"); ok {
		t.Error("unset pass-through name should not appear")
	}
	// no duplicate keys
	count := 0
	for _, e := range out {
		if strings.HasPrefix(e, "SHARED=") {
			count++
		}
	}
	if count != 1 {
		t.Errorf("SHARED appears %d times", count)
	}
}

func TestMergeRunEnvRolePassThrough(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("ROLE_VAR", "role-value")

	out := mergeRunEnv([]string{"PATH=/bin"}, &board.Board{}, []string{"ROLE_VAR"}, dir)
	if v, _ := envValue(out, "ROLE_VAR"); v != "role-value" {
		t.Errorf("ROLE_VAR = %q", v)
	}

	// no overrides → env passed through unchanged
	base := []string{"PATH=/bin"}
	if got := mergeRunEnv(base, &board.Board{}, nil, dir); len(got) != 1 || got[0] != "PATH=/bin" {
		t.Errorf("unchanged env expected, got %v", got)
	}
}

func TestSetupScriptSeesEnvFile(t *testing.T) {
	project := t.TempDir()
	work := t.TempDir()
	logPath := filepath.Join(t.TempDir(), "run.log")

	writeEnvFile(t, project, "SETUP_MARKER=secret-from-file\n")
	script := "#!/bin/bash\necho \"$SETUP_MARKER\" > \"$VIBECOCKPIT_TASK_DIR/seen\"\n"
	if err := os.WriteFile(filepath.Join(project, ".vibecockpit", "setup.sh"), []byte(script), 0755); err != nil {
		t.Fatal(err)
	}

	if _, err := runSetupScript(&board.Board{}, nil, project, work, logPath); err != nil {
		t.Fatal(err)
	}
	seen, err := os.ReadFile(filepath.Join(work, "seen"))
	if err != nil || strings.TrimSpace(string(seen)) != "secret-from-file" {
		t.Errorf("setup script env = %q, %v", seen, err)
	}
}
