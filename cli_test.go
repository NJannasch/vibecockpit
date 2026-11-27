package main

import (
	"testing"
	"time"

	"vibecockpit/internal/inventory"
	"vibecockpit/internal/provider"
)

func TestFilterSessions(t *testing.T) {
	now := time.Now().UTC()
	sessions := []provider.Session{
		{
			ID: "top-active", Provider: "agy", ProjectName: "Workspace",
			ProjectPath: "/home/nils/Documents/Workspace",
			Modified:    now.Add(-5 * time.Minute), IsActive: true,
		},
		{
			ID: "subagent-1", Provider: "agy", ProjectName: "Workspace",
			ProjectPath: "/home/nils/Documents/Workspace",
			Modified:    now.Add(-4 * time.Minute), ParentSessionID: "top-active",
		},
		{
			ID: "old-claude", Provider: "claude", ProjectName: "other",
			ProjectPath: "/home/nils/Documents/other",
			Modified:    now.AddDate(0, 0, -45),
		},
	}

	// Default hides subagents
	got := filterSessions(sessions, listFilter{})
	if len(got) != 2 {
		t.Fatalf("default filter: got %d, want 2", len(got))
	}

	// IncludeSubagents shows all 3
	got = filterSessions(sessions, listFilter{IncludeSubagents: true})
	if len(got) != 3 {
		t.Fatalf("include subagents: got %d, want 3", len(got))
	}

	// ActiveOnly + Provider + Days + Project + Limit
	got = filterSessions(sessions, listFilter{
		Provider:   "agy",
		Project:    "work",
		Days:       7,
		ActiveOnly: true,
		Limit:      1,
	})
	if len(got) != 1 || got[0].ID != "top-active" {
		t.Fatalf("combined filter: got %+v, want [top-active]", got)
	}
}

func TestFilterInventory(t *testing.T) {
	inv := &inventory.Inventory{
		Skills: []inventory.Skill{
			{Name: "vibecockpit", Description: "Search FTS5 memory", Source: "agents-global", Path: "/home/u/.agents/skills/vibecockpit/SKILL.md"},
			{Name: "wrangler", Description: "Cloudflare Workers CLI", Source: "agents-global", Path: "/home/u/.agents/skills/wrangler/SKILL.md"},
		},
		InstructionFiles: []inventory.InstructionFile{
			{Type: "AGENTS.md", ProjectName: "Workspace", Path: "/home/u/Workspace/AGENTS.md"},
			{Type: "CLAUDE.md", ProjectName: "vibecockpit", Path: "/home/u/Workspace/vibecockpit/CLAUDE.md"},
		},
	}

	out, want := filterInventory(inv, "skills,instructions", "fts5")
	if !want["skills"] || !want["instructions"] {
		t.Fatalf("expected skills and instructions in want, got %+v", want)
	}
	if len(out.Skills) != 1 || out.Skills[0].Name != "vibecockpit" {
		t.Fatalf("skills filter: got %+v", out.Skills)
	}
	if len(out.InstructionFiles) != 0 {
		t.Fatalf("instructions filter should be 0 for 'fts5', got %+v", out.InstructionFiles)
	}
}
