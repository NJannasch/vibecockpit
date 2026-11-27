package inventory

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

func scanSkills(projectPaths []string) []Skill {
	var skills []Skill
	seenPath := map[string]bool{}
	appendUnique := func(items []Skill) {
		for _, item := range items {
			key := filepath.Clean(item.Path)
			if item.Type == "plugin" {
				key = item.Source + ":" + item.Name + ":" + key
			}
			if seenPath[key] {
				continue
			}
			seenPath[key] = true
			skills = append(skills, item)
		}
	}

	home, _ := os.UserHomeDir()

	// Claude Code global commands
	globalCmds := filepath.Join(home, ".claude", "commands")
	found := scanCommandDir(globalCmds, "claude-global")
	logScan(globalCmds, "commands-dir", len(found) > 0)
	appendUnique(found)

	// Claude Code installed plugins
	pluginPath := filepath.Join(home, ".claude", "plugins", "installed_plugins.json")
	pf := scanClaudePlugins(pluginPath)
	logScan(pluginPath, "plugins", len(pf) > 0)
	appendUnique(pf)

	// Global Agent Skills directories (*/SKILL.md)
	globalSkillDirs := []struct {
		dir    string
		source string
	}{
		{filepath.Join(home, ".agents", "skills"), "agents-global"},
		{filepath.Join(home, ".claude", "skills"), "claude-global"},
		{filepath.Join(home, ".codex", "skills"), "codex-global"},
		{filepath.Join(home, ".gemini", "skills"), "gemini-global"},
		{filepath.Join(home, ".gemini", "antigravity", "skills"), "antigravity-global"},
		{filepath.Join(home, ".config", "opencode", "skills"), "opencode-global"},
	}
	for _, g := range globalSkillDirs {
		sf := scanSkillDirs(g.dir, g.source)
		logScan(g.dir, "skills-dir", len(sf) > 0)
		appendUnique(sf)
	}

	// Per-project commands, legacy SKILLS/*.md, and modern */SKILL.md directories
	seen := map[string]bool{}
	for _, pp := range projectPaths {
		if pp == "" || seen[pp] {
			continue
		}
		seen[pp] = true
		projName := filepath.Base(pp)
		projSource := "project:" + projName

		cmdDir := filepath.Join(pp, ".claude", "commands")
		f := scanCommandDir(cmdDir, projSource)
		logScan(cmdDir, "commands-dir", len(f) > 0)
		appendUnique(f)

		legacySkillsDir := filepath.Join(pp, "SKILLS")
		sf := scanCommandDir(legacySkillsDir, projSource)
		logScan(legacySkillsDir, "skills-dir", len(sf) > 0)
		for i := range sf {
			sf[i].Type = "skill"
		}
		appendUnique(sf)

		for _, rel := range []string{
			filepath.Join(".agents", "skills"),
			filepath.Join(".claude", "skills"),
			filepath.Join(".codex", "skills"),
			"skills",
		} {
			dir := filepath.Join(pp, rel)
			foundSkills := scanSkillDirs(dir, projSource)
			logScan(dir, "skills-dir", len(foundSkills) > 0)
			appendUnique(foundSkills)
		}

		// Single-skill repository root (<project>/SKILL.md)
		rootSkill := filepath.Join(pp, "SKILL.md")
		if sk, ok := parseSkillFile(rootSkill, projName, projSource); ok {
			logScan(rootSkill, "skill-file", true)
			appendUnique([]Skill{sk})
		}
	}

	return skills
}

// scanSkillDirs discovers SKILL.md files up to two levels beneath dir,
// covering both <dir>/<skill>/SKILL.md and nested namespaces like
// <dir>/.system/<skill>/SKILL.md.
func scanSkillDirs(dir, source string) []Skill {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}

	var skills []Skill
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		subDir := filepath.Join(dir, e.Name())
		direct := filepath.Join(subDir, "SKILL.md")
		if sk, ok := parseSkillFile(direct, e.Name(), source); ok {
			skills = append(skills, sk)
			continue
		}

		// One extra level (e.g. ~/.codex/skills/.system/<skill>/SKILL.md)
		nested, err := os.ReadDir(subDir)
		if err != nil {
			continue
		}
		for _, ne := range nested {
			if !ne.IsDir() {
				continue
			}
			nestedPath := filepath.Join(subDir, ne.Name(), "SKILL.md")
			if sk, ok := parseSkillFile(nestedPath, ne.Name(), source); ok {
				skills = append(skills, sk)
			}
		}
	}
	return skills
}

func parseSkillFile(path, fallbackName, source string) (Skill, bool) {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return Skill{}, false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return Skill{}, false
	}
	name, desc := parseSkillFrontmatter(string(data))
	if name == "" {
		name = fallbackName
	}
	return Skill{
		Name:        name,
		Description: desc,
		Type:        "skill",
		Source:      source,
		Path:        path,
	}, true
}

// parseSkillFrontmatter extracts name and description from YAML frontmatter.
// Supports single-line values and folded/literal multiline blocks (>, >-, |, |-).
func parseSkillFrontmatter(content string) (name, description string) {
	content = strings.ReplaceAll(content, "\r\n", "\n")
	if !strings.HasPrefix(content, "---\n") {
		return "", ""
	}
	rest := content[4:]
	end := strings.Index(rest, "\n---")
	if end < 0 {
		return "", ""
	}
	fm := rest[:end]
	lines := strings.Split(fm, "\n")

	for i := 0; i < len(lines); i++ {
		line := lines[i]
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		// Skip indented continuation lines handled below
		if strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t") {
			continue
		}
		colon := strings.Index(line, ":")
		if colon < 0 {
			continue
		}
		key := strings.TrimSpace(line[:colon])
		val := strings.TrimSpace(line[colon+1:])

		if val == ">" || val == ">-" || val == "|" || val == "|-" {
			var parts []string
			for i+1 < len(lines) {
				next := lines[i+1]
				if strings.HasPrefix(next, " ") || strings.HasPrefix(next, "\t") {
					i++
					if t := strings.TrimSpace(next); t != "" {
						parts = append(parts, t)
					}
				} else if strings.TrimSpace(next) == "" {
					i++
				} else {
					break
				}
			}
			val = strings.Join(parts, " ")
		} else {
			val = strings.Trim(val, `"'`)
		}

		switch key {
		case "name":
			name = val
		case "description":
			description = val
		}
	}
	return name, description
}

func scanCommandDir(dir, source string) []Skill {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}

	var skills []Skill
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
			continue
		}
		name := strings.TrimSuffix(e.Name(), ".md")
		skills = append(skills, Skill{
			Name:   name,
			Type:   "command",
			Source: source,
			Path:   filepath.Join(dir, e.Name()),
		})
	}
	return skills
}

func scanClaudePlugins(path string) []Skill {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}

	// v2 format: {"version": 2, "plugins": {"name@marketplace": [...]}}
	var v2 struct {
		Version int                        `json:"version"`
		Plugins map[string][]struct {
			Scope       string `json:"scope"`
			ProjectPath string `json:"projectPath"`
		} `json:"plugins"`
	}
	if json.Unmarshal(data, &v2) == nil && v2.Version >= 2 && len(v2.Plugins) > 0 {
		var skills []Skill
		for fullName := range v2.Plugins {
			name := fullName
			if i := strings.Index(name, "@"); i > 0 {
				name = name[:i]
			}
			skills = append(skills, Skill{
				Name:   name,
				Type:   "plugin",
				Source: "claude-plugin",
				Path:   path,
			})
		}
		return skills
	}

	// v1 fallback
	var v1 []struct {
		Name    string `json:"name"`
		Package string `json:"package_name"`
	}
	if json.Unmarshal(data, &v1) == nil {
		var skills []Skill
		for _, p := range v1 {
			n := p.Name
			if n == "" {
				n = p.Package
			}
			if n == "" {
				continue
			}
			skills = append(skills, Skill{
				Name:   n,
				Type:   "plugin",
				Source: "claude-plugin",
				Path:   path,
			})
		}
		return skills
	}

	return nil
}
