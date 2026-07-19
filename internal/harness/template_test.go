package harness

import (
	"testing"

	"vibecockpit/internal/board"
	"vibecockpit/internal/config"
)

func TestApplyTemplate(t *testing.T) {
	tmpl := config.TaskTemplate{
		Role:        "implement",
		Tool:        "claude",
		Model:       "claude-sonnet-4-6",
		Priority:    "high",
		Description: "Playbook: write unit tests first, then implement.",
		Acceptance:  []string{"run: go test ./..."},
		MCP:         []string{"github"},
	}

	// empty task gets everything
	task := &board.Task{Title: "do it"}
	ApplyTemplate(task, tmpl)
	if task.Role != "implement" || task.Tool != "claude" || task.Model != "claude-sonnet-4-6" {
		t.Errorf("fields not applied: %+v", task)
	}
	if task.Priority != "high" {
		t.Errorf("priority = %q", task.Priority)
	}
	if task.Description != tmpl.Description {
		t.Errorf("description = %q", task.Description)
	}
	if len(task.Acceptance) != 1 || task.Acceptance[0] != "run: go test ./..." {
		t.Errorf("acceptance = %v", task.Acceptance)
	}
	if len(task.MCP) != 1 || task.MCP[0] != "github" {
		t.Errorf("mcp = %v", task.MCP)
	}
}

func TestApplyTemplateExplicitWins(t *testing.T) {
	tmpl := config.TaskTemplate{
		Role:        "implement",
		Priority:    "high",
		Description: "Playbook instructions.",
		Acceptance:  []string{"run: make check"},
	}
	task := &board.Task{
		Title:       "specific ask",
		Role:        "fixer",
		Priority:    "low",
		Description: "Fix the login crash.",
		Acceptance:  []string{"run: go test ./internal/login/"},
	}
	ApplyTemplate(task, tmpl)
	if task.Role != "fixer" || task.Priority != "low" {
		t.Errorf("explicit values overwritten: %+v", task)
	}
	if len(task.Acceptance) != 1 || task.Acceptance[0] != "run: go test ./internal/login/" {
		t.Errorf("explicit acceptance overwritten: %v", task.Acceptance)
	}
	// template description prefixes the task's own text
	want := "Playbook instructions.\n\nFix the login crash."
	if task.Description != want {
		t.Errorf("description = %q, want %q", task.Description, want)
	}
}
