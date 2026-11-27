package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"sort"
	"sync"
	"text/tabwriter"

	tea "github.com/charmbracelet/bubbletea"

	"vibecockpit/internal/config"
	"vibecockpit/internal/costs"
	"vibecockpit/internal/demo"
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
	"vibecockpit/internal/provider/copilot"
	"vibecockpit/internal/provider/cursoragent"
	"vibecockpit/internal/provider/dsh"
	"vibecockpit/internal/provider/gemini"
	"vibecockpit/internal/provider/kimi"
	"vibecockpit/internal/provider/opencode"
	"vibecockpit/internal/provider/pi"
	"vibecockpit/internal/scancache"
	"vibecockpit/internal/tui"
	"vibecockpit/internal/web"
)

var version = "dev"

func main() {
	listFlag := flag.Bool("list", false, "list sessions non-interactively and exit")
	jsonFlag := flag.Bool("json", false, "output as JSON (with --list)")
	providerFlag := flag.String("provider", "", "filter sessions by provider (with --list)")
	projectFlag := flag.String("project", "", "filter sessions by project name/path substring (with --list)")
	cwdFlag := flag.Bool("cwd", false, "filter sessions to the current working directory (with --list)")
	daysFlag := flag.Int("days", 0, "filter sessions modified within the last N days (with --list)")
	activeFlag := flag.Bool("active", false, "only include active sessions (with --list)")
	limitFlag := flag.Int("limit", 0, "maximum number of sessions to show (with --list)")
	includeSubagentsFlag := flag.Bool("include-subagents", false, "include child/subagent sessions (with --list)")
	noCacheFlag := flag.Bool("no-cache", false, "bypass disk scan cache (with --list)")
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

	if args := flag.Args(); len(args) > 0 {
		switch args[0] {
		case "memory", "resume", "doctor", "costs", "secrets", "inventory":
		default:
			fmt.Fprintf(os.Stderr, "Unknown command: %s\nUse --help or subcommands: memory, resume, doctor, costs, secrets, inventory.\n", args[0])
			os.Exit(1)
		}
	}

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
		lf := listFilter{
			Provider:         *providerFlag,
			Project:          *projectFlag,
			CWD:              *cwdFlag,
			Days:             *daysFlag,
			ActiveOnly:       *activeFlag,
			IncludeSubagents: *includeSubagentsFlag,
			Limit:            *limitFlag,
			NoCache:          *noCacheFlag || *demoFlag,
		}
		if *jsonFlag {
			printSessionsJSON(providers, lf)
		} else {
			printSessions(providers, lf)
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
		srv := mcpserver.NewServer(providers, version, cfg.NewProjectDir, memIdx)
		srv.SetDiskCache(scancache.New(providers))
		if err := srv.Run(); err != nil {
			fmt.Fprintf(os.Stderr, "MCP error: %v\n", err)
			os.Exit(1)
		}
		return
	}

	if args := flag.Args(); len(args) > 0 {
		switch args[0] {
		case "memory":
			runMemory(providers, args[1:])
		case "resume":
			runResume(cfg, providers, args[1:])
		case "doctor":
			runDoctor(cfg, providers, args[1:])
		case "costs":
			runCosts(providers, args[1:])
		case "secrets":
			runSecrets(cfg, providers, args[1:])
		case "inventory":
			runInventory(cfg, providers, args[1:])
		}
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
	ds := dsh.New()
	reg.Register(builtin.New("dsh", "DeepSeek Harness", "◒", ds, ds.Available))
	piProvider := pi.New()
	reg.Register(builtin.New("pi", "Pi", "π", piProvider, piProvider.Available))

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

func scanAllConcurrent(providers []provider.Provider, logErrors bool) []provider.Session {
	var (
		wg  sync.WaitGroup
		mu  sync.Mutex
		all []provider.Session
	)
	for _, prov := range providers {
		wg.Add(1)
		go func(p provider.Provider) {
			defer wg.Done()
			sessions, err := p.ScanSessions(context.Background())
			if err != nil {
				if logErrors {
					fmt.Fprintf(os.Stderr, "Error scanning %s: %v\n", p.Name(), err)
				}
				return
			}
			mu.Lock()
			all = append(all, sessions...)
			mu.Unlock()
		}(prov)
	}
	wg.Wait()
	sort.Slice(all, func(i, j int) bool {
		return all[i].Modified.After(all[j].Modified)
	})
	return all
}

func printSessions(providers []provider.Provider, lf listFilter) {
	w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, styleDim("PROVIDER\tPROJECT\tSUMMARY\tMODEL\tBRANCH\tMSGS\tMODIFIED\tACTIVE"))
	sessions := filterSessions(scanFiltered(providers, lf.Provider, lf.NoCache, true), lf)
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
			if s.ActivePID > 0 {
				active = styleGreen(fmt.Sprintf("● PID %d", s.ActivePID))
			} else {
				active = styleGreen("● active")
			}
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%d\t%s\t%s\n",
			styleProvider(s.Provider), styleBold(s.ProjectName), summary, styleDim(s.Model),
			s.GitBranch, s.MessageCount, styleDim(s.Modified.Format("2006-01-02 15:04")), active)
	}
	_ = w.Flush()
}

func printSessionsJSON(providers []provider.Provider, lf listFilter) {
	all := filterSessions(scanFiltered(providers, lf.Provider, lf.NoCache, false), lf)
	for i := range all {
		all[i].EstCostUSD = costs.EstimateCost(all[i].Model, all[i].Tokens)
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	_ = enc.Encode(all)
}

func findProvider(providers []provider.Provider, name string) provider.Provider {
	for _, p := range providers {
		if p.Name() == name {
			return p
		}
	}
	return nil
}
