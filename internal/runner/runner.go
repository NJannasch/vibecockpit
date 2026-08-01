package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"vibecockpit/internal/board"
	"vibecockpit/internal/config"
)

type RunOpts struct {
	TaskID    string
	BoardName string
	Isolation string // "none", "worktree"
	Headless  bool   // true when spawned from web UI (no stdin, log to file)
}

type toolConfig struct {
	bin      string
	mcpFile  string
	mcpKey   string
	permFile string
}

func Run(cfg *config.Config, opts RunOpts) error {
	boards, err := board.Discover(cfg.NewProjectDir)
	if err != nil {
		return fmt.Errorf("discover boards: %w", err)
	}

	var b *board.Board
	var task *board.Task
	if opts.BoardName != "" {
		b = board.FindBoard(boards, opts.BoardName)
		if b == nil {
			return fmt.Errorf("board %q not found", opts.BoardName)
		}
		task, _ = b.FindTask(opts.TaskID)
	} else {
		for _, bd := range boards {
			if t, _ := bd.FindTask(opts.TaskID); t != nil {
				b = bd
				task = t
				break
			}
		}
	}
	if task == nil {
		return fmt.Errorf("task %q not found", opts.TaskID)
	}

	tool := task.Tool
	if tool == "" {
		tool = b.Defaults.Tool
	}
	if tool == "" {
		tool = "claude"
	}

	model := task.Model
	if model == "" {
		model = b.Defaults.Model
	}

	// Role preset: fills in anything the task doesn't set explicitly and
	// contributes the role prompt, extra MCP servers and readonly mode.
	var rolePrompt string
	var roleMCP []string
	var roleEnv []string
	readonly := false
	maxIter := task.MaxIterations
	if task.Role != "" {
		if preset, ok := cfg.RolePresetFor(task.Role); ok {
			if task.Tool == "" && preset.Tool != "" {
				tool = preset.Tool
			}
			if task.Model == "" && preset.Model != "" {
				model = preset.Model
			}
			if maxIter <= 0 && preset.MaxIterations > 0 {
				maxIter = preset.MaxIterations
			}
			rolePrompt = resolveRolePrompt(task.Role, preset)
			roleMCP = preset.MCP
			roleEnv = preset.Env
			readonly = preset.Readonly
		} else {
			fmt.Fprintf(os.Stderr, "Warning: unknown role %q, running without preset\n", task.Role)
		}
	}

	projectDir := expandHome(b.Project)

	workDir := projectDir
	var worktreePath string
	if isGitRepo(projectDir) {
		var err error
		worktreePath, err = createWorktree(projectDir, task.ID)
		if err != nil {
			return fmt.Errorf("create worktree: %w", err)
		}
		workDir = worktreePath
		defer cleanupWorktree(projectDir, worktreePath, task.ID)
	}

	logPath := filepath.Join(os.TempDir(), fmt.Sprintf("vibecockpit-agent-%s.log", task.ID))
	var lastFailOutput string

	// Environment setup: the board's setup script (or the conventional
	// .vibecockpit/setup.sh) prepares the worktree — install deps,
	// codegen, warm caches. Output goes to the run log; a failure is
	// handed to the agent as context and seeds the ralph loop's retry.
	setupPrompt := ""
	if setupOutput, err := runSetupScript(b, roleEnv, projectDir, workDir, logPath); err != nil {
		fmt.Fprintf(os.Stderr, "Setup script failed: %v (output in run log)\n", err)
		lastFailOutput = setupOutput
		setupPrompt = "\n\nEnvironment setup failed with the following output:\n" + setupOutput +
			"\nFix the environment first, then complete the task."
	}

	prompt := composePrompt(task, workDir, cfg.AgentPrompt, rolePrompt) + setupPrompt
	tc := toolConfigFor(tool)

	binPath := resolveBin(cfg, tool, tc.bin)
	if binPath == "" {
		return fmt.Errorf("could not find %q in PATH — configure in settings provider_paths", tc.bin)
	}

	writeWorktreeGitignore(workDir)
	if worktreePath != "" {
		copyToolConfigs(projectDir, workDir, tool, cfg.ToolConfigFiles)
	}

	if err := ensureMCPConfig(workDir, tc, mergeMCPNames(task.MCP, roleMCP), cfg.MCPServers); err != nil {
		return fmt.Errorf("write MCP config: %w", err)
	}

	args := buildArgs(tc, model, prompt, readonly)
	notifyRun(RunEvent{Phase: "started", TaskID: task.ID, BoardName: b.Name, TaskTitle: task.Title, Project: b.Project, Tool: tool, Model: model, Role: task.Role, Review: isReviewRole(task.Role)})

	fmt.Printf("Spawning %s on task %q\n", tool, task.ID)
	fmt.Printf("  Project: %s\n", workDir)
	if worktreePath != "" {
		fmt.Printf("  Isolation: worktree\n")
	} else {
		fmt.Printf("  Isolation: none (not a git repo)\n")
	}
	fmt.Printf("  Model:   %s\n", model)
	fmt.Printf("  Prompt:  %s\n", truncate(prompt, 80))

	if err := b.MoveTaskBy(task.ID, "in-progress", "vibecockpit"); err != nil {
		return err
	}
	if err := b.Save(); err != nil {
		return err
	}
	if b.StatusComments {
		roleName := task.Role
		if roleName == "" {
			roleName = "default"
		}
		commentOnIssue(task, fmt.Sprintf("🤖 **VibeCockpit** agent started — role `%s`, tool `%s`.", roleName, tool))
	}

	if maxIter <= 0 {
		maxIter = 1
	}

	for iter := 1; iter <= maxIter; iter++ {
		if iter > 1 {
			fmt.Fprintf(os.Stderr, "\n=== Iteration %d/%d ===\n", iter, maxIter)
			retryPrompt := prompt + "\n\nPrevious attempt failed acceptance checks:\n" + lastFailOutput + "\nFix the issues and retry."
			args = buildArgs(tc, model, retryPrompt, readonly)
		}

		task.Iterations = iter
		_ = b.Save()

		cmd := exec.Command(binPath, args...)
		cmd.Dir = workDir
		cmd.Env = mergeRunEnv(buildEnv(cfg, binPath, task.ID), b, roleEnv, projectDir)
		var waitErr error

		if opts.Headless {
			logFile, err := os.Create(logPath)
			if err != nil {
				return fmt.Errorf("create log file: %w", err)
			}
			cmd.Stdout = logFile
			cmd.Stderr = logFile
			cmd.Stdin = nil
			if err := cmd.Start(); err != nil {
				logFile.Close()
				return fmt.Errorf("start agent: %w", err)
			}
			trackStart(task.ID, task.Title, b.Name, b.Project, tool, model, cmd.Process.Pid, workDir, logPath)
			waitErr = cmd.Wait()
			logFile.Close()
		} else {
			cmd.Stdin = os.Stdin
			cmd.Stdout = os.Stdout
			cmd.Stderr = os.Stderr
			if err := cmd.Start(); err != nil {
				return fmt.Errorf("start agent: %w", err)
			}
			trackStart(task.ID, task.Title, b.Name, b.Project, tool, model, cmd.Process.Pid, workDir, logPath)
			waitErr = cmd.Wait()
		}

		exitCode := 0
		if waitErr != nil {
			if exitErr, ok := waitErr.(*exec.ExitError); ok {
				exitCode = exitErr.ExitCode()
			} else {
				exitCode = 1
			}
			fmt.Fprintf(os.Stderr, "Agent %s iteration %d exited with error: %v\n", task.ID, iter, waitErr)
		}
		trackEnd(task.ID, exitCode)

		// Check automated acceptance criteria after every iteration so
		// observers and the Planner thread have a durable result even for
		// single-pass runs.
		failed, output := checkAcceptanceCriteria(task, workDir)
		status := "passed"
		if waitErr != nil || len(failed) > 0 {
			status = "failed"
		}
		notifyRun(RunEvent{Phase: "acceptance", TaskID: task.ID, BoardName: b.Name, TaskTitle: task.Title, Project: b.Project, Tool: tool, Model: model, Role: task.Role, Review: isReviewRole(task.Role), Iteration: iter, Status: status, Failed: failed, Output: output})
		if len(failed) == 0 {
			fmt.Fprintf(os.Stderr, "All acceptance criteria passed on iteration %d\n", iter)
		}
		if maxIter <= 1 || len(failed) == 0 {
			break
		}

		lastFailOutput = output
		if iter == maxIter {
			fmt.Fprintf(os.Stderr, "Max iterations (%d) reached. Moving to review.\n", maxIter)
		}
	}

	// Give the board a glancable one-line status: the last meaningful
	// thing the agent said. Headless runs log to file; interactive runs
	// have no agent output on disk, so there's nothing to extract.
	if opts.Headless {
		if line := lastLogLine(logPath); line != "" {
			task.Summary = line
		}
	}

	_ = b.MoveTaskBy(task.ID, "review", "vibecockpit")
	_ = b.Save()

	reviewOutput := ""
	if opts.Headless {
		reviewOutput = runLogExcerpt(logPath, 12000)
	}
	notifyRun(RunEvent{Phase: "completed", TaskID: task.ID, BoardName: b.Name, TaskTitle: task.Title, Project: b.Project, Tool: tool, Model: model, Role: task.Role, Review: isReviewRole(task.Role), Iteration: task.Iterations, Status: reviewStatus(reviewOutput, task.Role), Output: reviewOutput})

	if b.StatusComments {
		comment := "🤖 **VibeCockpit** agent finished — task moved to review."
		if task.Summary != "" {
			comment += "\n\n" + task.Summary
		}
		commentOnIssue(task, comment)
	}

	return nil
}

// ghCommentExec is a seam for tests — runs the gh CLI.
var ghCommentExec = func(args ...string) error {
	return exec.Command("gh", args...).Run()
}

// parseExternalRef extracts the repo and issue/PR number from a
// "github:owner/repo#123" external reference.
func parseExternalRef(ref string) (repo, number string, ok bool) {
	rest, found := strings.CutPrefix(ref, "github:")
	if !found {
		return "", "", false
	}
	repo, number, found = strings.Cut(rest, "#")
	if !found || repo == "" || number == "" {
		return "", "", false
	}
	return repo, number, true
}

// commentOnIssue posts a status comment to the GitHub issue/PR the task
// originated from (ExternalRef "github:owner/repo#123"). Best-effort:
// failures are logged, never fatal. `gh issue comment` also works on PRs.
func commentOnIssue(t *board.Task, text string) {
	repo, number, ok := parseExternalRef(t.ExternalRef)
	if !ok {
		return
	}
	if err := ghCommentExec("issue", "comment", number, "--repo", repo, "--body", text); err != nil {
		fmt.Fprintf(os.Stderr, "warning: gh issue comment on %s#%s failed: %v\n", repo, number, err)
	}
}

// DirectTask provides task-like data for scheduled jobs that don't have a board task.
type DirectTask struct {
	Title   string
	Prompt  string
	Tool    string
	Model   string
	Project string
	MCP     []string
}

// RunDirect runs an agent without a board task — used by the scheduler.
func RunDirect(cfg *config.Config, opts RunOpts, dt DirectTask) error {
	tool := dt.Tool
	if tool == "" {
		tool = "claude"
	}
	model := dt.Model
	tc := toolConfigFor(tool)

	binPath := resolveBin(cfg, tool, tc.bin)
	if binPath == "" {
		return fmt.Errorf("could not find %q in PATH", tc.bin)
	}

	prompt := dt.Prompt
	if cfg.AgentPrompt != "" {
		prompt = cfg.AgentPrompt + "\n\n" + prompt
	}

	args := buildArgs(tc, model, prompt, false)
	logPath := filepath.Join(os.TempDir(), fmt.Sprintf("vibecockpit-job-%s.log", opts.TaskID))

	workDir := dt.Project
	if workDir == "" {
		workDir = cfg.NewProjectDir
	}
	workDir = expandHome(workDir)

	if err := ensureMCPConfig(workDir, tc, dt.MCP, cfg.MCPServers); err != nil {
		fmt.Fprintf(os.Stderr, "Warning: could not write MCP config: %v\n", err)
	}

	cmd := exec.Command(binPath, args...)
	cmd.Dir = workDir
	cmd.Env = buildEnv(cfg, binPath, opts.TaskID)

	logFile, err := os.Create(logPath)
	if err != nil {
		return fmt.Errorf("create log file: %w", err)
	}
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	cmd.Stdin = nil

	if err := cmd.Start(); err != nil {
		logFile.Close()
		return fmt.Errorf("start agent: %w", err)
	}
	trackStart(opts.TaskID, dt.Title, opts.BoardName, workDir, tool, model, cmd.Process.Pid, cmd.Dir, logPath)

	waitErr := cmd.Wait()
	logFile.Close()

	exitCode := 0
	if waitErr != nil {
		if exitErr, ok := waitErr.(*exec.ExitError); ok {
			exitCode = exitErr.ExitCode()
		} else {
			exitCode = 1
		}
	}
	trackEnd(opts.TaskID, exitCode)

	if exitCode != 0 {
		return fmt.Errorf("agent exited with code %d", exitCode)
	}
	return nil
}

var instructionFiles = []string{
	"CLAUDE.md", "AGENTS.md", "GEMINI.md", "OPENCODE.md",
	".cursorrules", "codex.md", "CODEX.md",
	".github/copilot-instructions.md",
	".windsurfrules",
	"Makefile", "package.json", "pyproject.toml", "Cargo.toml",
}

const defaultAgentPrompt = `IMPORTANT instructions:
1. Commit your changes with descriptive commit messages before finishing.
2. Write your progress to .vibecockpit/STATUS.md including what you did, what's left, and any blockers.
3. Check for CI/quality gate files (Makefile, package.json scripts, .github/workflows/, pyproject.toml, Cargo.toml) and run the appropriate checks before finishing (e.g. make check, npm test, go test, cargo test).
4. Do NOT commit .mcp.json or other VibeCockpit config files.
5. Update STATUS.md before exiting.`

func composePrompt(t *board.Task, projectDir, customPrompt, rolePrompt string) string {
	var parts []string

	if rolePrompt != "" {
		parts = append(parts, rolePrompt+"\n")
	}

	var found []string
	for _, f := range instructionFiles {
		if _, err := os.Stat(filepath.Join(projectDir, f)); err == nil {
			found = append(found, f)
		}
	}
	if len(found) > 0 {
		parts = append(parts, "Read "+strings.Join(found, " and ")+" first for project conventions.\n")
	}

	agentPrompt := customPrompt
	if agentPrompt == "" {
		agentPrompt = defaultAgentPrompt
	}
	parts = append(parts, agentPrompt+"\n")

	parts = append(parts, t.Title)
	if t.Description != "" {
		parts = append(parts, "\n"+t.Description)
	}
	if t.ExternalURL != "" {
		parts = append(parts, "\nExternal reference: "+t.ExternalURL+" — use `gh` to view details and comments.")
	}
	if len(t.Acceptance) > 0 {
		parts = append(parts, "\nAcceptance criteria:")
		for _, a := range t.Acceptance {
			parts = append(parts, "- "+a)
		}
	}
	return strings.Join(parts, "\n")
}

// resolveRolePrompt returns the prompt text for a role: inline prompt
// first, then prompt_file, then the built-in default for known roles.
func resolveRolePrompt(role string, preset config.RolePreset) string {
	if preset.Prompt != "" {
		return preset.Prompt
	}
	if preset.PromptFile != "" {
		if data, err := os.ReadFile(expandHome(preset.PromptFile)); err == nil {
			return strings.TrimSpace(string(data))
		}
	}
	return config.DefaultRolePrompts[role]
}

// mergeMCPNames concatenates task- and role-level MCP server names,
// deduplicated, order preserved.
func mergeMCPNames(taskMCP, roleMCP []string) []string {
	seen := make(map[string]bool)
	var out []string
	for _, n := range append(append([]string{}, taskMCP...), roleMCP...) {
		if n != "" && !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	return out
}

func toolConfigFor(tool string) toolConfig {
	switch tool {
	case "claude":
		return toolConfig{
			bin:      "claude",
			mcpFile:  ".mcp.json",
			mcpKey:   "mcpServers",
			permFile: ".claude/settings.local.json",
		}
	case "codex":
		return toolConfig{
			bin:     "codex",
			mcpFile: "codex.json",
			mcpKey:  "mcpServers",
		}
	case "gemini":
		return toolConfig{
			bin:     "gemini",
			mcpFile: ".gemini/settings.json",
			mcpKey:  "mcpServers",
		}
	case "agy":
		return toolConfig{
			bin:     "agy",
			mcpFile: ".gemini/settings.json",
			mcpKey:  "mcpServers",
		}
	case "opencode":
		return toolConfig{
			bin:     "opencode",
			mcpFile: "opencode.json",
			mcpKey:  "mcp",
		}
	default:
		return toolConfig{bin: tool, mcpFile: ".mcp.json", mcpKey: "mcpServers"}
	}
}

func buildArgs(tc toolConfig, model, prompt string, readonly bool) []string {
	return buildArgsWithSession(tc, model, prompt, readonly, "")
}

// BuildArgsWithSession adds provider-native continuation flags when a provider
// exposes a stable non-interactive resume command. An empty session ID keeps
// the original fresh-run behavior.
func buildArgsWithSession(tc toolConfig, model, prompt string, readonly bool, sessionID string) []string {
	switch tc.bin {
	case "claude":
		args := []string{}
		if sessionID != "" {
			args = append(args, "--resume", sessionID)
		}
		args = append(args, "-p", prompt, "--permission-mode", "dontAsk", "--allowedTools")
		if readonly {
			args = append(args, readonlyAllowedTools()...)
		} else {
			args = append(args, defaultAllowedTools()...)
		}
		if model != "" {
			args = append(args, "--model", model)
		}
		return args
	case "codex":
		args := []string{"exec"}
		if sessionID != "" {
			args = append(args, "resume", sessionID)
		}
		if readonly {
			args = append(args, "--sandbox", "read-only")
		}
		if model != "" {
			args = append(args, "--model", model)
		}
		args = append(args, prompt)
		return args
	case "gemini":
		args := []string{"--yolo"}
		if sessionID != "" {
			args = append(args, "--resume", sessionID)
		}
		args = append(args, "-p", prompt)
		if model != "" {
			args = append(args, "--model", model)
		}
		return args
	case "agy":
		args := []string{"--dangerously-skip-permissions"}
		if sessionID != "" {
			args = append(args, "--conversation", sessionID)
		}
		return append(args, "-p", prompt)
	case "opencode":
		args := []string{"run"}
		if model != "" {
			args = append(args, "--model", model)
		}
		args = append(args, prompt)
		return args
	case "kimi":
		if sessionID != "" {
			args := []string{"--session", sessionID, "--prompt", prompt}
			if model != "" {
				args = append(args, "--model", model)
			}
			return args
		}
		args := []string{"--prompt", prompt}
		if model != "" {
			args = append(args, "--model", model)
		}
		return args
	default:
		return []string{prompt}
	}
}

// ensureMCPConfig writes the tool's MCP config file in projectDir. The
// built-in vibecockpit server is always present; any additional named
// servers are resolved against the user's mcp_servers registry.
func ensureMCPConfig(projectDir string, tc toolConfig, names []string, registry map[string]config.MCPServerDef) error {
	mcpPath := filepath.Join(projectDir, tc.mcpFile)

	existing := make(map[string]any)
	if data, err := os.ReadFile(mcpPath); err == nil {
		_ = json.Unmarshal(data, &existing)
	}

	servers, ok := existing[tc.mcpKey].(map[string]any)
	if !ok {
		servers = make(map[string]any)
	}

	if _, exists := servers["vibecockpit"]; !exists {
		if tc.mcpKey == "mcp" {
			servers["vibecockpit"] = map[string]any{
				"type":    "local",
				"command": []string{"vibecockpit", "--mcp"},
			}
		} else {
			servers["vibecockpit"] = map[string]any{
				"command": "vibecockpit",
				"args":    []string{"--mcp"},
			}
		}
	}

	for _, name := range names {
		if name == "vibecockpit" {
			continue
		}
		if _, exists := servers[name]; exists {
			continue
		}
		def, ok := registry[name]
		if !ok {
			fmt.Fprintf(os.Stderr, "Warning: MCP server %q not in config mcp_servers, skipped\n", name)
			continue
		}
		servers[name] = mcpServerEntry(tc.mcpKey, def)
	}

	existing[tc.mcpKey] = servers

	data, err := json.MarshalIndent(existing, "", "  ")
	if err != nil {
		return err
	}

	if err := os.MkdirAll(filepath.Dir(mcpPath), 0755); err != nil {
		return err
	}
	return os.WriteFile(mcpPath, append(data, '\n'), 0644)
}

// mcpServerEntry renders one server definition in the shape the target
// tool expects (opencode's "mcp" key differs from the common format).
func mcpServerEntry(mcpKey string, def config.MCPServerDef) map[string]any {
	if mcpKey == "mcp" {
		if def.URL != "" {
			return map[string]any{"type": "remote", "url": def.URL}
		}
		return map[string]any{"type": "local", "command": append([]string{def.Command}, def.Args...)}
	}
	if def.URL != "" {
		return map[string]any{"url": def.URL}
	}
	return map[string]any{"command": def.Command, "args": def.Args}
}

func buildEnv(cfg *config.Config, binPath, taskID string) []string {
	env := os.Environ()

	env = append(env, "VIBECOCKPIT_TASK="+taskID)

	var prepend []string
	for _, p := range cfg.ExtraPath {
		prepend = append(prepend, expandHome(p))
	}
	binDir := filepath.Dir(binPath)
	if binDir != "." && binDir != "" {
		prepend = append(prepend, binDir)
	}

	if len(prepend) > 0 {
		extra := strings.Join(prepend, string(os.PathListSeparator))
		for i, e := range env {
			if strings.HasPrefix(e, "PATH=") {
				env[i] = "PATH=" + extra + string(os.PathListSeparator) + e[5:]
				break
			}
		}
	}

	return env
}

func resolveBin(cfg *config.Config, provName, bin string) string {
	if p, ok := cfg.ProviderPaths[provName]; ok {
		p = expandHome(p)
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	if p, err := exec.LookPath(bin); err == nil {
		return p
	}
	return ""
}

func expandHome(path string) string {
	if strings.HasPrefix(path, "~/") {
		home, _ := os.UserHomeDir()
		return home + path[1:]
	}
	return path
}

// setupTimeout bounds one environment-setup run.
var setupTimeout = 10 * time.Minute

// runSetupScript executes the board's setup script inside workDir. The
// script is read from the main project dir, so it works even when the
// freshly created worktree doesn't have it committed. Output is
// appended to the run log; on failure the (truncated) output is
// returned for prompt context. A missing script is not an error.
func runSetupScript(b *board.Board, roleEnv []string, projectDir, workDir, logPath string) (string, error) {
	script := b.Setup
	if script == "" {
		script = ".vibecockpit/setup.sh"
	}
	path := filepath.Join(projectDir, script)
	if _, err := os.Stat(path); err != nil {
		return "", nil
	}

	appendRunLog(logPath, "=== setup ("+script+") ===")
	ctx, cancel := context.WithTimeout(context.Background(), setupTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "bash", path)
	cmd.Dir = workDir
	env := append(os.Environ(), "VIBECOCKPIT_TASK_DIR="+workDir)
	cmd.Env = mergeRunEnv(env, b, roleEnv, projectDir)
	// Killing bash orphans its children, which keep the output pipes
	// open — WaitDelay bounds how long we block on them.
	cmd.WaitDelay = 2 * time.Second
	out, runErr := cmd.CombinedOutput()
	appendRunLog(logPath, string(out))

	truncated := truncate(string(out), 4000)
	if ctx.Err() == context.DeadlineExceeded {
		return truncated, fmt.Errorf("setup script %s timed out after %s", script, setupTimeout)
	}
	if runErr != nil {
		return truncated, fmt.Errorf("setup script %s: %w", script, runErr)
	}
	return "", nil
}

func appendRunLog(logPath, text string) {
	f, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0644)
	if err != nil {
		return
	}
	defer func() { _ = f.Close() }()
	fmt.Fprintln(f, text)
}

// ansiRe matches terminal escape sequences so status lines extracted
// from agent output stay readable on the board.
var ansiRe = regexp.MustCompile("\x1b\\[[0-9;?]*[a-zA-Z]")

// lastLogLine returns the last meaningful line of a run log: ANSI
// codes stripped, spinner/progress noise (no letters or digits)
// skipped. Reads at most the trailing 64 KiB. Empty when nothing
// usable is found.
func lastLogLine(logPath string) string {
	f, err := os.Open(logPath)
	if err != nil {
		return ""
	}
	defer func() { _ = f.Close() }()

	const tail = 64 << 10
	var data []byte
	if st, err := f.Stat(); err == nil && st.Size() > tail {
		if _, err := f.Seek(-tail, io.SeekEnd); err == nil {
			data, _ = io.ReadAll(f)
		}
	} else {
		data, _ = io.ReadAll(f)
	}

	lines := strings.Split(string(data), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(ansiRe.ReplaceAllString(lines[i], ""))
		if line == "" || !strings.ContainsAny(line, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789") {
			continue
		}
		return truncate(line, 200)
	}
	return ""
}

func isReviewRole(role string) bool {
	normalized := strings.ToLower(strings.TrimSpace(role))
	return normalized == "critic" || strings.Contains(normalized, "review")
}

func reviewStatus(output, role string) string {
	if !isReviewRole(role) {
		return "completed"
	}
	upper := strings.ToUpper(output)
	if idx := strings.LastIndex(upper, "VERDICT:"); idx >= 0 {
		verdict := strings.TrimSpace(upper[idx+len("VERDICT:"):])
		if strings.HasPrefix(verdict, "PASS") {
			return "passed"
		}
		if strings.HasPrefix(verdict, "FAIL") {
			return "failed"
		}
	}
	return "completed"
}

func runLogExcerpt(logPath string, max int) string {
	if max <= 0 {
		return ""
	}
	data, err := os.ReadFile(logPath)
	if err != nil {
		return ""
	}
	if len(data) > max {
		data = data[len(data)-max:]
	}
	return strings.TrimSpace(ansiRe.ReplaceAllString(string(data), ""))
}

func createWorktree(projectDir, taskID string) (string, error) {
	worktreeDir := filepath.Join(projectDir, ".vibecockpit", "worktrees", taskID)
	branch := "vibecockpit/" + taskID

	// Clean up previous run if exists
	rmCmd := exec.Command("git", "worktree", "remove", "--force", worktreeDir)
	rmCmd.Dir = projectDir
	_ = rmCmd.Run()
	delCmd := exec.Command("git", "branch", "-D", branch)
	delCmd.Dir = projectDir
	_ = delCmd.Run()

	if err := os.MkdirAll(filepath.Dir(worktreeDir), 0755); err != nil {
		return "", err
	}
	cmd := exec.Command("git", "worktree", "add", "-b", branch, worktreeDir, "HEAD")
	cmd.Dir = projectDir
	if out, err := cmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("git worktree add: %s: %w", strings.TrimSpace(string(out)), err)
	}
	return worktreeDir, nil
}

func cleanupWorktree(projectDir, worktreePath, taskID string) {
	// Auto-commit any uncommitted changes before removing worktree
	statusCmd := exec.Command("git", "status", "--porcelain")
	statusCmd.Dir = worktreePath
	if out, err := statusCmd.Output(); err == nil && len(strings.TrimSpace(string(out))) > 0 {
		addCmd := exec.Command("git", "add", "-A")
		addCmd.Dir = worktreePath
		_ = addCmd.Run()
		commitCmd := exec.Command("git", "commit", "-m", "wip: uncommitted agent changes (auto-saved by vibecockpit)")
		commitCmd.Dir = worktreePath
		_ = commitCmd.Run()
		fmt.Println("Auto-committed uncommitted agent changes")
	}

	cmd := exec.Command("git", "worktree", "remove", worktreePath)
	cmd.Dir = projectDir
	_ = cmd.Run()

	branch := "vibecockpit/" + taskID
	fmt.Printf("Worktree removed. Branch %q preserved.\n", branch)
	fmt.Printf("  Review: git diff main...%s\n", branch)
	fmt.Printf("  Merge:  git merge %s\n", branch)
	fmt.Printf("  Delete: git branch -D %s\n", branch)
}

func checkAcceptanceCriteria(t *board.Task, workDir string) (failed []string, output string) {
	var outputs []string
	for _, criterion := range t.Acceptance {
		if !strings.HasPrefix(criterion, "run:") {
			continue
		}
		cmdStr := strings.TrimSpace(strings.TrimPrefix(criterion, "run:"))
		parts := strings.Fields(cmdStr)
		if len(parts) == 0 {
			continue
		}
		cmd := exec.Command(parts[0], parts[1:]...)
		cmd.Dir = workDir
		out, err := cmd.CombinedOutput()
		if err != nil {
			failed = append(failed, criterion)
			outputs = append(outputs, fmt.Sprintf("FAIL: %s\n%s", cmdStr, string(out)))
		} else {
			outputs = append(outputs, fmt.Sprintf("PASS: %s", cmdStr))
		}
	}
	return failed, strings.Join(outputs, "\n")
}

var toolConfigMap = map[string][]string{
	"claude":   {".mcp.json"},
	"codex":    {"codex.json", ".codex/config.toml"},
	"gemini":   {".gemini/settings.json"},
	"agy":      {".gemini/settings.json"},
	"opencode": {"opencode.json"},
	"cursor":   {".cursor/mcp.json"},
}

func copyToolConfigs(srcDir, dstDir, tool string, customFiles map[string]string) {
	home, _ := os.UserHomeDir()
	globalPaths := map[string]string{
		"opencode.json":         filepath.Join(home, ".config", "opencode", "opencode.json"),
		".gemini/settings.json": filepath.Join(home, ".gemini", "settings.json"),
		".codex/config.toml":    filepath.Join(home, ".codex", "config.toml"),
	}

	var files []string
	cfgValue := customFiles[tool]
	skipProject := strings.Contains(cfgValue, "no-project")
	skipGlobal := strings.Contains(cfgValue, "no-global")

	if strings.HasPrefix(cfgValue, "custom:") {
		customPath := strings.TrimPrefix(cfgValue, "custom:")
		if customPath != "" {
			files = []string{customPath}
		}
	} else {
		files = toolConfigMap[tool]
		if files == nil {
			files = []string{".mcp.json"}
		}
	}

	for _, f := range files {
		dst := filepath.Join(dstDir, f)
		if _, err := os.Stat(dst); err == nil {
			continue
		}

		var src string
		if !skipProject {
			candidate := filepath.Join(srcDir, f)
			if _, err := os.Stat(candidate); err == nil {
				src = candidate
			}
		}
		if src == "" && !skipGlobal {
			if globalPath, ok := globalPaths[f]; ok {
				if _, err := os.Stat(globalPath); err == nil {
					src = globalPath
				}
			}
		}
		if src == "" {
			continue
		}

		data, err := os.ReadFile(src)
		if err != nil {
			continue
		}
		_ = os.MkdirAll(filepath.Dir(dst), 0755)
		_ = os.WriteFile(dst, data, 0644)
	}
}

func writeWorktreeGitignore(workDir string) {
	ignore := "# VibeCockpit agent config — do not commit\n.mcp.json\n.vibecockpit/\n.claude/\n.codex/\n.gemini/\n.cursor/mcp.json\ncodex.json\nopencode.json\n"
	gitignorePath := filepath.Join(workDir, ".gitignore")
	if existing, err := os.ReadFile(gitignorePath); err == nil {
		if !strings.Contains(string(existing), ".mcp.json") {
			ignore = string(existing) + "\n" + ignore
		} else {
			return
		}
	}
	_ = os.WriteFile(gitignorePath, []byte(ignore), 0644)
}

func isGitRepo(dir string) bool {
	cmd := exec.Command("git", "rev-parse", "--git-dir")
	cmd.Dir = dir
	return cmd.Run() == nil
}

func defaultAllowedTools() []string {
	return []string{
		"Read", "Edit", "Write",
		"Bash(git *)", "Bash(ls *)", "Bash(find *)", "Bash(grep *)", "Bash(cat *)",
		"Bash(go *)", "Bash(npm *)", "Bash(npx *)", "Bash(make *)",
		"Bash(python *)", "Bash(pip *)", "Bash(cargo *)", "Bash(rustc *)",
		"Bash(node *)", "Bash(bun *)", "Bash(pnpm *)", "Bash(yarn *)",
		"Bash(test *)", "Bash(echo *)", "Bash(mkdir *)", "Bash(cp *)", "Bash(mv *)",
		"mcp__vibecockpit",
	}
}

// readonlyAllowedTools is the reduced set for readonly roles (triage,
// critic): inspection plus gh for comments, no writes.
func readonlyAllowedTools() []string {
	return []string{
		"Read", "Grep", "Glob", "WebFetch", "WebSearch",
		"Bash(git status)", "Bash(git diff *)", "Bash(git log *)", "Bash(git show *)",
		"Bash(gh *)",
		"mcp__vibecockpit",
	}
}

// SupportedTools returns tool IDs that have explicit non-interactive support.
func SupportedTools() []string {
	return []string{"claude", "codex", "kimi", "gemini", "agy", "opencode"}
}

// ToolConfigFor exposes toolConfigFor for use by the chat package.
func ToolConfigFor(tool string) ToolConfig {
	tc := toolConfigFor(tool)
	return ToolConfig{Bin: tc.bin, MCPFile: tc.mcpFile, MCPKey: tc.mcpKey, PermFile: tc.permFile}
}

// ToolConfig is the public version of toolConfig.
type ToolConfig struct {
	Bin      string
	MCPFile  string
	MCPKey   string
	PermFile string
}

// ResolveBin exposes resolveBin for use by the chat package.
func ResolveBin(cfg *config.Config, provName, bin string) string {
	return resolveBin(cfg, provName, bin)
}

// BuildArgs exposes buildArgs for use by the chat package.
func BuildArgs(tc ToolConfig, model, prompt string) []string {
	return BuildArgsWithSession(tc, model, prompt, false, "")
}

// BuildArgsWithSession exposes provider-native continuation arguments to Chat.
func BuildArgsWithSession(tc ToolConfig, model, prompt string, readonly bool, sessionID string) []string {
	return buildArgsWithSession(toolConfig{bin: tc.Bin, mcpFile: tc.MCPFile, mcpKey: tc.MCPKey, permFile: tc.PermFile}, model, prompt, readonly, sessionID)
}

// BuildEnvForChat builds environment variables for chat agent processes.
func BuildEnvForChat(cfg *config.Config, binPath string) []string {
	return buildEnv(cfg, binPath, "")
}

// EnsureMCPConfigPublic exposes ensureMCPConfig for use by the chat package.
func EnsureMCPConfigPublic(dir string, tc ToolConfig) error {
	return ensureMCPConfig(dir, toolConfig{bin: tc.Bin, mcpFile: tc.MCPFile, mcpKey: tc.MCPKey, permFile: tc.PermFile}, nil, nil)
}

func truncate(s string, max int) string {
	s = strings.ReplaceAll(s, "\n", " ")
	if len(s) > max {
		return s[:max-3] + "..."
	}
	return s
}
