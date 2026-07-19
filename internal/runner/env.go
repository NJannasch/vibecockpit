package runner

import (
	"os"
	"path/filepath"
	"strings"

	"vibecockpit/internal/board"
)

// Env injection for agent runs. Secrets never live in config or board
// YAML — only references do:
//
//   - .vibecockpit/env in the project dir holds KEY=VALUE pairs (keep
//     the file 0600) and is overlaid onto every run's environment.
//   - board env: and role preset env: list variable *names* that are
//     passed through from the vibecockpit process environment.
//
// The file always wins over pass-through values for the same key; both
// override the inherited process environment.

// loadEnvFile parses KEY=VALUE lines from projectDir/.vibecockpit/env.
// Blank lines and #-comments are ignored; an optional "export " prefix
// is stripped. A missing file is not an error.
func loadEnvFile(projectDir string) []string {
	data, err := os.ReadFile(filepath.Join(projectDir, ".vibecockpit", "env"))
	if err != nil {
		return nil
	}
	var out []string
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		if !strings.Contains(line, "=") {
			continue
		}
		out = append(out, line)
	}
	return out
}

// mergeRunEnv overlays run-specific variables onto a base environment:
// first the project's .vibecockpit/env entries, then pass-through of
// the names listed in the board's and role preset's env: fields.
// Overridden keys are replaced in place, never duplicated.
func mergeRunEnv(env []string, b *board.Board, roleEnv []string, projectDir string) []string {
	overrides := map[string]string{}
	for _, entry := range loadEnvFile(projectDir) {
		if k, v, ok := strings.Cut(entry, "="); ok {
			overrides[k] = v
		}
	}
	for _, name := range append(append([]string{}, b.Env...), roleEnv...) {
		if _, defined := overrides[name]; defined {
			continue // the env file is the secrets store; it wins
		}
		if v, ok := os.LookupEnv(name); ok {
			overrides[name] = v
		}
	}
	if len(overrides) == 0 {
		return env
	}

	out := make([]string, 0, len(env)+len(overrides))
	replaced := map[string]bool{}
	for _, e := range env {
		k, _, _ := strings.Cut(e, "=")
		if v, ok := overrides[k]; ok {
			out = append(out, k+"="+v)
			replaced[k] = true
		} else {
			out = append(out, e)
		}
	}
	for k, v := range overrides {
		if !replaced[k] {
			out = append(out, k+"="+v)
		}
	}
	return out
}
