package harness

import (
	"vibecockpit/internal/board"
	"vibecockpit/internal/config"
)

// ApplyTemplate expands a named playbook onto a freshly created task.
// Explicit values win: only empty task fields are filled. The template
// description becomes a prefix above the task's own description — the
// playbook holds the standing instructions, the task the specific ask.
func ApplyTemplate(t *board.Task, tmpl config.TaskTemplate) {
	if t.Role == "" {
		t.Role = tmpl.Role
	}
	if t.Tool == "" {
		t.Tool = tmpl.Tool
	}
	if t.Model == "" {
		t.Model = tmpl.Model
	}
	if t.Priority == "" {
		t.Priority = tmpl.Priority
	}
	if len(t.Acceptance) == 0 {
		t.Acceptance = tmpl.Acceptance
	}
	if len(t.MCP) == 0 {
		t.MCP = tmpl.MCP
	}
	if tmpl.Description != "" {
		if t.Description == "" {
			t.Description = tmpl.Description
		} else {
			t.Description = tmpl.Description + "\n\n" + t.Description
		}
	}
}

// resolvePlaybook looks up a named playbook in the config. Unknown or
// empty names resolve to nil so a typo never blocks syncing or webhook
// handling — the task is just created without a playbook.
func resolvePlaybook(cfg *config.Config, name string) *config.TaskTemplate {
	if name == "" {
		return nil
	}
	if tmpl, ok := cfg.Templates[name]; ok {
		return &tmpl
	}
	return nil
}
