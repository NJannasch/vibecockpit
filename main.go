package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"text/tabwriter"

	tea "github.com/charmbracelet/bubbletea"

	"vibecockpit/internal/board"
	"vibecockpit/internal/config"
	"vibecockpit/internal/runner"
	"vibecockpit/internal/costs"
	"vibecockpit/internal/demo"
	"vibecockpit/internal/harness"
	"vibecockpit/internal/install"
	"vibecockpit/internal/launcher"
	mcpserver "vibecockpit/internal/mcp"
	"vibecockpit/internal/memory"
	"vibecockpit/internal/plugin"
	"vibecockpit/internal/plugin/builtin"
	"vibecockpit/internal/plugin/remote"
	"vibecockpit/internal/provider"
	"vibecockpit/internal/provider/agy"
	"vibecockpit/internal/provider/antigravity"
	"vibecockpit/internal/provider/claude"
	"vibecockpit/internal/provider/claudedesktop"
	"vibecockpit/internal/provider/codex"
	"vibecockpit/internal/provider/cursoragent"
	"vibecockpit/internal/provider/copilot"
	"vibecockpit/internal/provider/gemini"
	"vibecockpit/internal/provider/kimi"
	"vibecockpit/internal/provider/opencode"
	"vibecockpit/internal/tui"
	"vibecockpit/internal/web"
)

var version = "dev"

func main() {
	listFlag := flag.Bool("list", false, "list sessions non-interactively and exit")
	jsonFlag := flag.Bool("json", false, "output as JSON (with --list)")
	webFlag := flag.Bool("web", false, "start the web UI (opens in browser)")
	mcpFlag := flag.Bool("mcp", false, "start as MCP server (JSON-RPC over stdio)")
	portFlag := flag.Int("port", 3456, "port for the web UI")
	bindFlag := flag.String("bind", "127.0.0.1", "address to bind the web UI to (use 0.0.0.0 for LAN, requires --token)")
	tokenFlag := flag.String("token", "", "bearer token required for non-loopback requests (or set VIBECOCKPIT_TOKEN)")
	installFlag := flag.Bool("install", false, "install binary to ~/.local/bin and create desktop entry")
	uninstallFlag := flag.Bool("uninstall", false, "remove the installed binary, app launcher, and autostart service")
	autostartFlag := flag.Bool("autostart", false, "register as a login service (systemd/launchd)")
	removeAutostartFlag := flag.Bool("remove-autostart", false, "remove the login service")
	yesFlag := flag.Bool("yes", false, "skip confirmation prompts (for scripted installs)")
	demoFlag := flag.Bool("demo", false, "load demo data for screenshots and testing")
	versionFlag := flag.Bool("version", false, "print version and exit")
	flag.Parse()

	if *versionFlag {
		fmt.Println("vibecockpit " + version)
		return
	}

	installOpts := install.Options{Force: *yesFlag}

	if *installFlag {
		if err := install.Install(installOpts); err != nil {
			fmt.Fprintf(os.Stderr, "Install error: %v\n", err)
			os.Exit(1)
		}
		return
	}

	if *uninstallFlag {
		if err := install.Uninstall(installOpts); err != nil {
			fmt.Fprintf(os.Stderr, "Uninstall error: %v\n", err)
			os.Exit(1)
		}
		return
	}

	if *autostartFlag {
		if err := install.SetupAutostart(*portFlag, installOpts); err != nil {
			fmt.Fprintf(os.Stderr, "Autostart error: %v\n", err)
			os.Exit(1)
		}
		return
	}

	if *removeAutostartFlag {
		if err := install.RemoveAutostart(); err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
		return
	}

	cfg := config.Load()
	if cfg.Version != version {
		cfg.Version = version
		_ = cfg.Save()
	}
	registry := buildRegistry(cfg)

	var providers []provider.Provider
	if *demoFlag {
		providers = []provider.Provider{demo.New()}
	} else {
		providers = registry.Providers()
	}

	if *listFlag {
		if *jsonFlag {
			printSessionsJSON(providers)
		} else {
			printSessions(providers)
		}
		return
	}

	if *webFlag {
		token := *tokenFlag
		if token == "" {
			token = os.Getenv("VIBECOCKPIT_TOKEN")
		}
		if err := web.Start(cfg, providers, web.StartOpts{
			Port:    *portFlag,
			Bind:    *bindFlag,
			Token:   token,
			Version: version,
		}); err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
		return
	}

	if *mcpFlag {
		if !cfg.EnableMCP {
			fmt.Fprintln(os.Stderr, "MCP server is disabled. Enable it in config.yaml:\n\n  enable_mcp: true")
			os.Exit(1)
		}
		// Memory index — best-effort. Lets the MCP server expose
		// search_memory; if it can't open, search_memory returns an
		// "unavailable" placeholder and the rest still works.
		var memIdx *memory.Index
		if path, err := memory.DefaultPath(); err == nil {
			if mi, err := memory.Open(path); err == nil {
				memIdx = mi
			} else {
				fmt.Fprintf(os.Stderr, "memory index unavailable: %v\n", err)
			}
		}
		srv := mcpserver.NewServer(providers, version, cfg.NewProjectDir, cfg, memIdx)
		if err := srv.Run(); err != nil {
			fmt.Fprintf(os.Stderr, "MCP error: %v\n", err)
			os.Exit(1)
		}
		return
	}

	if args := flag.Args(); len(args) > 0 && args[0] == "board" {
		runBoard(cfg, args[1:])
		return
	}

	if args := flag.Args(); len(args) > 0 && args[0] == "run" {
		runTask(cfg, args[1:])
		return
	}

	if args := flag.Args(); len(args) > 0 && args[0] == "memory" {
		runMemory(providers, args[1:])
		return
	}

	m := tui.New(cfg, providers)
	p := tea.NewProgram(m, tea.WithAltScreen())

	result, err := p.Run()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}

	model := result.(tui.Model)
	action := model.GetAction()

	switch action.Kind {
	case "resume":
		s := action.Session
		prov := findProvider(providers, s.Provider)
		if prov == nil {
			fmt.Fprintf(os.Stderr, "Unknown provider: %s\n", s.Provider)
			os.Exit(1)
		}
		if err := launcher.Launch(cfg, prov, *s); err != nil {
			fmt.Fprintf(os.Stderr, "Launch error: %v\n", err)
			os.Exit(1)
		}

	case "new":
		if err := os.MkdirAll(action.Dir, 0755); err != nil {
			fmt.Fprintf(os.Stderr, "Could not create directory: %v\n", err)
			os.Exit(1)
		}
		prov := providers[0]
		if err := launcher.LaunchNew(cfg, prov, action.Dir); err != nil {
			fmt.Fprintf(os.Stderr, "Launch error: %v\n", err)
			os.Exit(1)
		}
	}
}

func buildRegistry(cfg *config.Config) *plugin.Registry {
	reg := plugin.NewRegistry(cfg)

	oc := opencode.New()
	cx := codex.New()

	reg.Register(builtin.New("claude", "Claude Code", "◆", claude.New(), func() bool {
		home, _ := os.UserHomeDir()
		_, err := os.Stat(home + "/.claude/projects")
		return err == nil
	}))
	reg.Register(builtin.New("claude-desktop", "Claude Desktop", "⬢", claudedesktop.New(), claudedesktop.Available))
	reg.Register(builtin.New("opencode", "OpenCode", "◇", oc, oc.Available))
	reg.Register(builtin.New("codex", "Codex CLI", "◈", cx, cx.Available))
	reg.Register(builtin.New("copilot", "Copilot CLI", "◉", copilot.New(), copilot.New().Available))
	reg.Register(builtin.New("gemini", "Gemini CLI", "✦", gemini.New(), gemini.New().Available))
	reg.Register(builtin.New("cursor", "Cursor Agent", "●", cursoragent.New(), cursoragent.Available))
	reg.Register(builtin.New("antigravity", "Antigravity", "▲", antigravity.New(cfg.NewProjectDir), antigravity.Available))
	reg.Register(builtin.New("agy", "Agy CLI", "◈", agy.New(cfg.NewProjectDir), agy.Available))
	k := kimi.New()
	reg.Register(builtin.New("kimi", "Kimi Code", "☾", k, k.Available))

	for i, src := range cfg.RemoteSources {
		id := fmt.Sprintf("remote-%d", i)
		name := "Remote"
		if n, ok := src["name"].(string); ok {
			name = n
			id = "remote-" + n
		}
		rp := remote.New(id, name)
		if cfg.PluginConfigs == nil {
			cfg.PluginConfigs = make(map[string]map[string]any)
		}
		cfg.PluginConfigs[id] = src
		reg.Register(rp)
	}

	_ = reg.InitAll()
	return reg
}

func printSessions(providers []provider.Provider) {
	w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "PROVIDER\tPROJECT\tSUMMARY\tMODEL\tBRANCH\tMSGS\tMODIFIED\tACTIVE")
	for _, prov := range providers {
		sessions, err := prov.ScanSessions(context.Background())
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error scanning %s: %v\n", prov.Name(), err)
			continue
		}
		for _, s := range sessions {
			summary := s.Summary
			if summary == "" {
				summary = s.FirstPrompt
			}
			if len(summary) > 50 {
				summary = summary[:47] + "..."
			}
			active := ""
			if s.IsActive {
				active = fmt.Sprintf("PID %d", s.ActivePID)
			}
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%d\t%s\t%s\n",
				prov.Name(), s.ProjectName, summary, s.Model,
				s.GitBranch, s.MessageCount, s.Modified.Format("2006-01-02 15:04"), active)
		}
	}
	_ = w.Flush()
}

func printSessionsJSON(providers []provider.Provider) {
	var all []provider.Session
	for _, prov := range providers {
		sessions, err := prov.ScanSessions(context.Background())
		if err != nil {
			continue
		}
		for i := range sessions {
			sessions[i].EstCostUSD = costs.EstimateCost(sessions[i].Model, sessions[i].Tokens)
		}
		all = append(all, sessions...)
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	enc.Encode(all)
}

func findProvider(providers []provider.Provider, name string) provider.Provider {
	for _, p := range providers {
		if p.Name() == name {
			return p
		}
	}
	return nil
}

func runBoard(cfg *config.Config, args []string) {
	if len(args) == 0 {
		args = []string{"list"}
	}

	w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)

	switch args[0] {
	case "list":
		boards, err := board.Discover(cfg.NewProjectDir)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
		if len(boards) == 0 {
			fmt.Println("No boards found.")
			fmt.Printf("Create one: vibecockpit board create <name> --project <path>\n")
			fmt.Printf("Or place a board.yaml in ~/.config/vibecockpit/boards/\n")
			return
		}
		fmt.Fprintln(w, "BOARD\tPROJECT\tTASKS\tBACKLOG\tIN-PROGRESS\tDONE\tPATH")
		for _, b := range boards {
			counts := b.StatusCounts()
			fmt.Fprintf(w, "%s\t%s\t%d\t%d\t%d\t%d\t%s\n",
				b.Name, b.Project, len(b.Tasks),
				counts["backlog"], counts["in-progress"], counts["done"],
				b.FilePath)
		}
		_ = w.Flush()

	case "show":
		if len(args) < 2 {
			fmt.Fprintln(os.Stderr, "Usage: vibecockpit board show <name>")
			os.Exit(1)
		}
		boards, _ := board.Discover(cfg.NewProjectDir)
		b := board.FindBoard(boards, args[1])
		if b == nil {
			fmt.Fprintf(os.Stderr, "Board %q not found\n", args[1])
			os.Exit(1)
		}
		fmt.Printf("Board: %s\nProject: %s\nTool: %s  Model: %s\n\n",
			b.Name, b.Project, b.Defaults.Tool, b.Defaults.Model)
		fmt.Fprintln(w, "ID\tTITLE\tSTATUS\tPRIORITY\tTOOL\tCOST\tSESSIONS")
		for _, t := range b.Tasks {
			tool := t.Tool
			if tool == "" {
				tool = b.Defaults.Tool
			}
			cost := ""
			if t.Cost > 0 {
				cost = fmt.Sprintf("$%.2f", t.Cost)
			}
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%d\n",
				t.ID, t.Title, t.Status, t.Priority, tool, cost, len(t.Sessions))
		}
		_ = w.Flush()

	case "create":
		if len(args) < 2 {
			fmt.Fprintln(os.Stderr, "Usage: vibecockpit board create <name> [--project <path>]")
			os.Exit(1)
		}
		name := args[1]
		project := "."
		for i := 2; i < len(args)-1; i++ {
			if args[i] == "--project" {
				project = args[i+1]
			}
		}
		b, err := board.CreateBoard(name, project)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
		fmt.Printf("Created board %q at %s\n", b.Name, b.FilePath)

	case "add":
		if len(args) < 2 {
			fmt.Fprintln(os.Stderr, "Usage: vibecockpit board add <board-name> --title \"...\" [--priority high] [--description \"...\"] [--template name]")
			os.Exit(1)
		}
		boards, _ := board.Discover(cfg.NewProjectDir)
		b := board.FindBoard(boards, args[1])
		if b == nil {
			fmt.Fprintf(os.Stderr, "Board %q not found\n", args[1])
			os.Exit(1)
		}
		var title, priority, description, template string
		for i := 2; i < len(args)-1; i++ {
			switch args[i] {
			case "--title":
				title = args[i+1]
			case "--priority":
				priority = args[i+1]
			case "--description":
				description = args[i+1]
			case "--template":
				template = args[i+1]
			}
		}
		if title == "" {
			fmt.Fprintln(os.Stderr, "Error: --title is required")
			os.Exit(1)
		}
		task := b.AddTask(title, priority, description)
		if template != "" {
			tmpl, ok := cfg.Templates[template]
			if !ok {
				fmt.Fprintf(os.Stderr, "Error: unknown template %q\n", template)
				os.Exit(1)
			}
			got, _ := b.FindTask(task.ID)
			harness.ApplyTemplate(got, tmpl)
		}
		if err := b.Save(); err != nil {
			fmt.Fprintf(os.Stderr, "Error saving: %v\n", err)
			os.Exit(1)
		}
		fmt.Printf("Added task %q (%s) to board %q\n", task.Title, task.ID, b.Name)

	case "move":
		if len(args) < 3 {
			fmt.Fprintln(os.Stderr, "Usage: vibecockpit board move <task-id> <status>")
			os.Exit(1)
		}
		taskID, newStatus := args[1], args[2]
		boards, _ := board.Discover(cfg.NewProjectDir)
		for _, b := range boards {
			if t, _ := b.FindTask(taskID); t != nil {
				if err := b.MoveTask(taskID, newStatus); err != nil {
					fmt.Fprintf(os.Stderr, "Error: %v\n", err)
					os.Exit(1)
				}
				if err := b.Save(); err != nil {
					fmt.Fprintf(os.Stderr, "Error saving: %v\n", err)
					os.Exit(1)
				}
				fmt.Printf("Moved %q to %q in board %q\n", taskID, newStatus, b.Name)
				return
			}
		}
		fmt.Fprintf(os.Stderr, "Task %q not found in any board\n", taskID)
		os.Exit(1)

	default:
		fmt.Fprintf(os.Stderr, "Unknown board command: %s\nCommands: list, show, create, add, move\n", args[0])
		os.Exit(1)
	}
}

func runTask(cfg *config.Config, args []string) {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "Usage: vibecockpit run <task-id> [--board <name>]")
		os.Exit(1)
	}
	opts := runner.RunOpts{TaskID: args[0]}
	for i := 1; i < len(args)-1; i++ {
		if args[i] == "--board" {
			opts.BoardName = args[i+1]
		}
		if args[i] == "--isolation" {
			opts.Isolation = args[i+1]
		}
	}
	harness.RegisterHooks(cfg)
	if err := runner.Run(cfg, opts); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}
