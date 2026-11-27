package inventory

import (
	"os"
	"path/filepath"
	"testing"
)

func TestParseSkillFrontmatter(t *testing.T) {
	cases := []struct {
		name     string
		input    string
		wantName string
		wantDesc string
	}{
		{
			name: "single line",
			input: "---\nname: my-skill\ndescription: \"Short summary\"\n---\n# Body\n",
			wantName: "my-skill",
			wantDesc: "Short summary",
		},
		{
			name: "folded multiline",
			input: "---\nname: vibecockpit\ndescription: >-\n  Use when searching past AI coding sessions\n  or querying costs.\n---\n# Body\n",
			wantName: "vibecockpit",
			wantDesc: "Use when searching past AI coding sessions or querying costs.",
		},
		{
			name:     "no frontmatter",
			input:    "# Just markdown\nHello",
			wantName: "",
			wantDesc: "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotName, gotDesc := parseSkillFrontmatter(tc.input)
			if gotName != tc.wantName {
				t.Errorf("name = %q, want %q", gotName, tc.wantName)
			}
			if gotDesc != tc.wantDesc {
				t.Errorf("description = %q, want %q", gotDesc, tc.wantDesc)
			}
		})
	}
}

func TestScanSkillsModernSkillMD(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	write := func(rel, content string) {
		p := filepath.Join(home, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// Global skills (~/.agents/skills and ~/.codex/skills/.system)
	write(".agents/skills/cloudflare/SKILL.md", "---\nname: cloudflare\ndescription: Deploy Workers\n---\n")
	write(".codex/skills/.system/skill-creator/SKILL.md", "---\nname: skill-creator\ndescription: >-\n  Create clean skills\n  with frontmatter.\n---\n")

	// Workspace + project skills
	ws := filepath.Join(home, "Workspace")
	write("Workspace/.agents/skills/vibecockpit/SKILL.md", "---\nname: vibecockpit\ndescription: Query session memory\n---\n")
	write("Workspace/myproj/skills/deploy-check/SKILL.md", "---\nname: deploy-check\ndescription: Verify deploy\n---\n")
	write("Workspace/single-skill/SKILL.md", "---\ndescription: Fallback to folder name\n---\n")

	inv := Scan(nil, ws)
	skills := inv.Skills

	byName := map[string]Skill{}
	for _, sk := range skills {
		byName[sk.Name] = sk
	}

	for _, want := range []struct {
		name   string
		source string
		desc   string
	}{
		{"cloudflare", "agents-global", "Deploy Workers"},
		{"skill-creator", "codex-global", "Create clean skills with frontmatter."},
		{"vibecockpit", "project:Workspace", "Query session memory"},
		{"deploy-check", "project:myproj", "Verify deploy"},
		{"single-skill", "project:single-skill", "Fallback to folder name"},
	} {
		got, ok := byName[want.name]
		if !ok {
			t.Errorf("missing expected skill %q (got %+v)", want.name, skills)
			continue
		}
		if got.Source != want.source {
			t.Errorf("skill %q source = %q, want %q", want.name, got.Source, want.source)
		}
		if got.Description != want.desc {
			t.Errorf("skill %q desc = %q, want %q", want.name, got.Description, want.desc)
		}
		if got.Type != "skill" {
			t.Errorf("skill %q type = %q, want skill", want.name, got.Type)
		}
	}
}
