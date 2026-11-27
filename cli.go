package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"text/tabwriter"
	"time"

	"vibecockpit/internal/config"
	"vibecockpit/internal/costs"
	"vibecockpit/internal/inventory"
	"vibecockpit/internal/launcher"
	"vibecockpit/internal/memory"
	"vibecockpit/internal/provider"
	"vibecockpit/internal/scancache"
	"vibecockpit/internal/scanner"
)

type listFilter struct {
	Provider         string
	Project          string
	CWD              bool
	Days             int
	ActiveOnly       bool
	IncludeSubagents bool
	Limit            int
	NoCache          bool
}

func scanFiltered(providers []provider.Provider, providerFilter string, noCache bool, logErrors bool) []provider.Session {
	if providerFilter == "" && !noCache {
		return scancache.New(providers).GetSessions(false)
	}
	var targets []provider.Provider
	for _, p := range providers {
		if providerFilter != "" && !strings.EqualFold(p.Name(), providerFilter) {
			continue
		}
		targets = append(targets, p)
	}
	return scanAllConcurrent(targets, logErrors)
}

func filterSessions(all []provider.Session, f listFilter) []provider.Session {
	var cwdPath string
	if f.CWD {
		if wd, err := os.Getwd(); err == nil {
			cwdPath = filepath.Clean(wd)
		}
	}
	projectLower := strings.ToLower(strings.TrimSpace(f.Project))
	var cutoff time.Time
	if f.Days > 0 {
		cutoff = time.Now().AddDate(0, 0, -f.Days)
	}

	out := make([]provider.Session, 0, len(all))
	for _, s := range all {
		if f.Provider != "" && !strings.EqualFold(s.Provider, f.Provider) {
			continue
		}
		if !f.IncludeSubagents && s.ParentSessionID != "" {
			continue
		}
		if f.ActiveOnly && !s.IsActive {
			continue
		}
		if !cutoff.IsZero() && s.Modified.Before(cutoff) {
			continue
		}
		if cwdPath != "" {
			sp := filepath.Clean(s.ProjectPath)
			if s.ProjectPath == "" || (sp != cwdPath && !strings.HasPrefix(sp, cwdPath+string(filepath.Separator)) && !strings.HasPrefix(cwdPath, sp+string(filepath.Separator))) {
				continue
			}
		}
		if projectLower != "" {
			if !strings.Contains(strings.ToLower(s.ProjectName), projectLower) &&
				!strings.Contains(strings.ToLower(s.ProjectPath), projectLower) {
				continue
			}
		}
		out = append(out, s)
		if f.Limit > 0 && len(out) >= f.Limit {
			break
		}
	}
	return out
}

func runResume(cfg *config.Config, providers []provider.Provider, args []string) {
	if err := dispatchResume(cfg, providers, args); err != nil {
		fmt.Fprintln(os.Stderr, err.Error())
		os.Exit(1)
	}
}

func dispatchResume(cfg *config.Config, providers []provider.Provider, args []string) error {
	fs := flag.NewFlagSet("resume", flag.ContinueOnError)
	cwdFlag := fs.Bool("cwd", false, "resume the most recent session for the current directory")
	lastFlag := fs.Bool("last", false, "resume the most recent session overall")
	provFlag := fs.String("provider", "", "restrict to a single provider (e.g. claude, codex, agy)")
	if err := fs.Parse(args); err != nil {
		return err
	}

	targetID := strings.TrimSpace(fs.Arg(0))
	if targetID == "" && !*cwdFlag && !*lastFlag {
		return fmt.Errorf("usage: vibecockpit resume [--provider X] (<session-id> | --cwd | --last)")
	}

	all := scanFiltered(providers, *provFlag, false, false)

	var match *provider.Session
	if targetID != "" {
		for i := range all {
			if all[i].ID == targetID || strings.HasPrefix(all[i].ID, targetID) {
				match = &all[i]
				break
			}
		}
		if match == nil {
			return fmt.Errorf("session %q not found", targetID)
		}
	} else {
		filtered := filterSessions(all, listFilter{
			Provider: *provFlag,
			CWD:      *cwdFlag,
			Limit:    1,
		})
		if len(filtered) == 0 {
			if *cwdFlag {
				return fmt.Errorf("no sessions found for current directory")
			}
			return fmt.Errorf("no sessions found")
		}
		match = &filtered[0]
	}

	prov := findProvider(providers, match.Provider)
	if prov == nil {
		return fmt.Errorf("unknown provider: %s", match.Provider)
	}
	fmt.Fprintf(os.Stderr, "Resuming %s session %s (%s)…\n", match.Provider, match.ID, match.ProjectName)
	return launcher.Launch(cfg, prov, *match)
}

func runDoctor(cfg *config.Config, providers []provider.Provider, args []string) {
	fs := flag.NewFlagSet("doctor", flag.ContinueOnError)
	jsonFlag := fs.Bool("json", false, "output as JSON")
	if err := fs.Parse(args); err != nil {
		os.Exit(1)
	}

	type providerReport struct {
		Name       string `json:"name"`
		Sessions   int    `json:"sessions"`
		Active     int    `json:"active"`
		ScanMs     int64  `json:"scanMs"`
		Error      string `json:"error,omitempty"`
	}
	type memoryReport struct {
		Available   bool   `json:"available"`
		Path        string `json:"path,omitempty"`
		Sessions    int    `json:"sessions,omitempty"`
		Messages    int    `json:"messages,omitempty"`
		BytesOnDisk int64  `json:"bytesOnDisk,omitempty"`
		Error       string `json:"error,omitempty"`
	}
	type doctorReport struct {
		Version   string           `json:"version"`
		EnableMCP bool             `json:"enableMcp"`
		Providers []providerReport `json:"providers"`
		Memory    memoryReport     `json:"memory"`
	}

	reports := make([]providerReport, len(providers))
	var wg sync.WaitGroup
	for i, p := range providers {
		wg.Add(1)
		go func(idx int, prov provider.Provider) {
			defer wg.Done()
			t0 := time.Now()
			sessions, err := prov.ScanSessions(context.Background())
			elapsed := time.Since(t0).Milliseconds()
			rep := providerReport{Name: prov.Name(), ScanMs: elapsed}
			if err != nil {
				rep.Error = err.Error()
			} else {
				rep.Sessions = len(sessions)
				for _, s := range sessions {
					if s.IsActive {
						rep.Active++
					}
				}
			}
			reports[idx] = rep
		}(i, p)
	}
	wg.Wait()

	var memRep memoryReport
	if path, err := memory.DefaultPath(); err == nil {
		memRep.Path = path
		if idx, err := memory.Open(path); err == nil {
			if st, err := idx.Stats(); err == nil {
				memRep.Available = true
				memRep.Sessions = st.Sessions
				memRep.Messages = st.Messages
				memRep.BytesOnDisk = st.BytesOnDisk
			} else {
				memRep.Error = err.Error()
			}
			_ = idx.Close()
		} else {
			memRep.Error = err.Error()
		}
	}

	report := doctorReport{
		Version:   version,
		EnableMCP: cfg.EnableMCP,
		Providers: reports,
		Memory:    memRep,
	}

	if *jsonFlag {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(report)
		return
	}

	fmt.Printf("%s %s\n", styleAccent("◆ VibeCockpit"), styleDim(report.Version))
	fmt.Printf("MCP enabled: %v\n\n", report.EnableMCP)
	w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, styleDim("PROVIDER\tSESSIONS\tACTIVE\tSCAN_MS\tSTATUS"))
	total := 0
	for _, r := range reports {
		status := styleGreen("ok")
		if r.Error != "" {
			status = styleRed("error: " + r.Error)
		}
		total += r.Sessions
		fmt.Fprintf(w, "%s\t%d\t%d\t%d\t%s\n", styleProvider(r.Name), r.Sessions, r.Active, r.ScanMs, status)
	}
	_ = w.Flush()
	fmt.Printf("\nTotal sessions: %d across %d providers\n", total, len(reports))
	if memRep.Available {
		fmt.Printf("Memory index:   %d sessions, %d messages (%.1f MiB) at %s\n",
			memRep.Sessions, memRep.Messages, float64(memRep.BytesOnDisk)/(1024*1024), memRep.Path)
	} else {
		fmt.Printf("Memory index:   unavailable (%s)\n", memRep.Error)
	}
}

func runCosts(providers []provider.Provider, args []string) {
	fs := flag.NewFlagSet("costs", flag.ContinueOnError)
	daysFlag := fs.Int("days", 30, "number of days to look back (0 for all time)")
	jsonFlag := fs.Bool("json", false, "output as JSON")
	noCacheFlag := fs.Bool("no-cache", false, "bypass disk scan cache")
	if err := fs.Parse(args); err != nil {
		os.Exit(1)
	}

	all := scanFiltered(providers, "", *noCacheFlag, false)
	for i := range all {
		all[i].EstCostUSD = costs.EstimateCost(all[i].Model, all[i].Tokens)
	}
	var since time.Time
	if *daysFlag > 0 {
		since = time.Now().AddDate(0, 0, -*daysFlag)
	}
	summary := costs.Aggregate(all, since)

	if *jsonFlag {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(summary)
		return
	}

	window := "all time"
	if *daysFlag > 0 {
		window = fmt.Sprintf("last %d days", *daysFlag)
	}
	fmt.Printf("Estimated API-equivalent cost (%s): $%.2f  (%d total tokens)\n\n",
		window, summary.TotalCostUSD, summary.TotalTokens)

	type provRow struct {
		name string
		pc   costs.ProviderCost
	}
	var provRows []provRow
	for k, v := range summary.ByProvider {
		provRows = append(provRows, provRow{name: k, pc: v})
	}
	sort.Slice(provRows, func(i, j int) bool { return provRows[i].pc.CostUSD > provRows[j].pc.CostUSD })

	w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "PROVIDER\tSESSIONS\tTOKENS\tEST_COST_USD")
	for _, r := range provRows {
		fmt.Fprintf(w, "%s\t%d\t%d\t$%.2f\n", r.name, r.pc.Sessions, r.pc.Tokens.TotalTokens, r.pc.CostUSD)
	}
	_ = w.Flush()

	type projRow struct {
		name string
		pc   costs.ProjectCost
	}
	var projRows []projRow
	for k, v := range summary.ByProject {
		projRows = append(projRows, projRow{name: k, pc: v})
	}
	sort.Slice(projRows, func(i, j int) bool { return projRows[i].pc.CostUSD > projRows[j].pc.CostUSD })
	if len(projRows) > 10 {
		projRows = projRows[:10]
	}
	if len(projRows) > 0 {
		fmt.Println("\nTop projects:")
		w2 := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(w2, "PROJECT\tPROVIDER\tSESSIONS\tEST_COST_USD")
		for _, r := range projRows {
			fmt.Fprintf(w2, "%s\t%s\t%d\t$%.2f\n", r.name, r.pc.Provider, r.pc.Sessions, r.pc.CostUSD)
		}
		_ = w2.Flush()
	}
}

func runSecrets(cfg *config.Config, providers []provider.Provider, args []string) {
	fs := flag.NewFlagSet("secrets", flag.ContinueOnError)
	provFlag := fs.String("provider", "", "scan only sessions from this provider")
	jsonFlag := fs.Bool("json", false, "output as JSON")
	if err := fs.Parse(args); err != nil {
		os.Exit(1)
	}

	targets := providers
	if *provFlag != "" {
		targets = nil
		for _, p := range providers {
			if strings.EqualFold(p.Name(), *provFlag) {
				targets = append(targets, p)
			}
		}
	}

	sc := scanner.New(targets, scanner.Config{
		SkipRules:  cfg.ScanSkipRules,
		ExtraHints: cfg.ScanExtraHints,
	})
	sc.Start()
	deadline := time.Now().Add(120 * time.Second)
	var status scanner.Status
	for time.Now().Before(deadline) {
		status = sc.GetStatus()
		if status.State == "done" {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}

	if *jsonFlag {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(status)
	} else if status.FindingCount == 0 {
		fmt.Printf("No secrets found across %d sessions.\n", status.SessionsTotal)
	} else {
		fmt.Printf("Found %d potential secret(s) across %d sessions:\n\n", status.FindingCount, status.SessionsTotal)
		w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(w, "PROVIDER\tPROJECT\tRULE\tMATCH\tSESSION")
		for _, f := range status.Findings {
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", f.Provider, f.ProjectName, f.RuleID, f.Match, f.SessionID)
		}
		_ = w.Flush()
	}

	if status.FindingCount > 0 {
		os.Exit(1)
	}
}

func runInventory(cfg *config.Config, providers []provider.Provider, args []string) {
	if err := dispatchInventory(cfg, providers, args); err != nil {
		fmt.Fprintln(os.Stderr, err.Error())
		os.Exit(1)
	}
}

func dispatchInventory(cfg *config.Config, providers []provider.Provider, args []string) error {
	fs := flag.NewFlagSet("inventory", flag.ContinueOnError)
	typeFlag := fs.String("type", "", "filter categories (comma-separated: skills, instructions, mcp, tools, models, memories, sensitive, extensions)")
	queryFlag := fs.String("query", "", "case-insensitive substring filter")
	dirFlag := fs.String("dir", "", "workspace directory to scan (defaults to configured workspace or current directory)")
	noCacheFlag := fs.Bool("no-cache", false, "bypass disk session cache and scan local providers")
	jsonFlag := fs.Bool("json", false, "output as JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}

	// Fast path: reuse cached sessions without stalling on unreachable SSH remotes.
	var sessions []provider.Session
	if !*noCacheFlag {
		sessions = scancache.New(providers).LoadCachedOnly()
	}
	if len(sessions) == 0 {
		var local []provider.Provider
		for _, p := range providers {
			if !strings.HasPrefix(p.Name(), "remote-") {
				local = append(local, p)
			}
		}
		sessions = scanAllConcurrent(local, false)
	}

	workspaceDir := strings.TrimSpace(*dirFlag)
	if workspaceDir == "" {
		workspaceDir = strings.TrimSpace(cfg.NewProjectDir)
	}
	if workspaceDir == "" {
		if wd, err := os.Getwd(); err == nil {
			workspaceDir = wd
		}
	}

	inv := inventory.Scan(sessions, workspaceDir)
	filtered, want := filterInventory(inv, *typeFlag, *queryFlag)

	if *jsonFlag {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(filtered)
	}

	if len(want) == 0 {
		fmt.Printf("VibeCockpit Inventory (%dms)\n", filtered.ScanDurationMs)
		fmt.Printf("  Skills:            %d\n", len(filtered.Skills))
		fmt.Printf("  Instruction files: %d\n", len(filtered.InstructionFiles))
		fmt.Printf("  MCP servers:       %d\n", len(filtered.MCPServers))
		fmt.Printf("  Installed tools:   %d\n", countInstalledTools(filtered.Tools))
		fmt.Printf("  Memories:          %d\n", len(filtered.Memories))
		fmt.Printf("  IDE extensions:    %d\n", len(filtered.IDEExtensions))
		fmt.Printf("  Sensitive files:   %d\n", len(filtered.SensitiveFiles))
		fmt.Println("\nTip: pass --type skills,instructions (or --json) for detailed entries.")
		return nil
	}

	if want["skills"] {
		fmt.Printf("Skills (%d)\n", len(filtered.Skills))
		w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(w, "NAME\tTYPE\tSOURCE\tPATH")
		for _, sk := range filtered.Skills {
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", sk.Name, sk.Type, sk.Source, sk.Path)
		}
		_ = w.Flush()
		fmt.Println()
	}
	if want["instructions"] {
		fmt.Printf("Instruction files (%d)\n", len(filtered.InstructionFiles))
		w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(w, "TYPE\tPROJECT\tPATH")
		for _, f := range filtered.InstructionFiles {
			fmt.Fprintf(w, "%s\t%s\t%s\n", f.Type, f.ProjectName, f.Path)
		}
		_ = w.Flush()
		fmt.Println()
	}
	if want["mcp"] {
		fmt.Printf("MCP servers (%d)\n", len(filtered.MCPServers))
		w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(w, "NAME\tSOURCE\tSCOPE\tCOMMAND/URL")
		for _, m := range filtered.MCPServers {
			target := m.Command
			if target == "" {
				target = m.URL
			}
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", m.Name, m.Source, m.Scope, target)
		}
		_ = w.Flush()
		fmt.Println()
	}
	if want["tools"] {
		fmt.Printf("Tools (%d)\n", len(filtered.Tools))
		w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(w, "ID\tNAME\tINSTALLED\tVERSION\tPATH")
		for _, t := range filtered.Tools {
			fmt.Fprintf(w, "%s\t%s\t%v\t%s\t%s\n", t.ID, t.Name, t.Installed, t.Version, t.BinaryPath)
		}
		_ = w.Flush()
		fmt.Println()
	}
	if want["models"] {
		fmt.Printf("Models (%d)\n", len(filtered.Models))
		w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(w, "PROVIDER\tMODEL\tSESSIONS\tLAST USED")
		for _, m := range filtered.Models {
			fmt.Fprintf(w, "%s\t%s\t%d\t%s\n", m.Provider, m.Model, m.SessionCount, m.LastUsed)
		}
		_ = w.Flush()
		fmt.Println()
	}
	if want["memories"] {
		fmt.Printf("Memories (%d)\n", len(filtered.Memories))
		w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(w, "NAME\tPROJECT\tPATH")
		for _, m := range filtered.Memories {
			fmt.Fprintf(w, "%s\t%s\t%s\n", m.Name, m.ProjectName, m.Path)
		}
		_ = w.Flush()
		fmt.Println()
	}
	if want["sensitive"] {
		fmt.Printf("Sensitive files (%d)\n", len(filtered.SensitiveFiles))
		w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(w, "RISK\tPROJECT\tNAME\tPATH")
		for _, sf := range filtered.SensitiveFiles {
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", sf.Risk, sf.ProjectName, sf.Name, sf.Path)
		}
		_ = w.Flush()
		fmt.Println()
	}
	if want["extensions"] {
		fmt.Printf("IDE extensions (%d)\n", len(filtered.IDEExtensions))
		w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(w, "IDE\tNAME\tID\tVERSION")
		for _, e := range filtered.IDEExtensions {
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", e.IDE, e.Name, e.ID, e.Version)
		}
		_ = w.Flush()
		fmt.Println()
	}

	return nil
}

func filterInventory(inv *inventory.Inventory, typeSpec, query string) (*inventory.Inventory, map[string]bool) {
	want := map[string]bool{}
	for _, raw := range strings.Split(typeSpec, ",") {
		switch strings.ToLower(strings.TrimSpace(raw)) {
		case "":
		case "skill", "skills":
			want["skills"] = true
		case "instruction", "instructions", "instructionfiles", "agents":
			want["instructions"] = true
		case "mcp", "mcpservers":
			want["mcp"] = true
		case "tool", "tools":
			want["tools"] = true
		case "model", "models":
			want["models"] = true
		case "memory", "memories":
			want["memories"] = true
		case "sensitive", "sensitivefiles":
			want["sensitive"] = true
		case "ext", "extension", "extensions", "ideextensions":
			want["extensions"] = true
		}
	}

	q := strings.ToLower(strings.TrimSpace(query))
	matchStr := func(fields ...string) bool {
		if q == "" {
			return true
		}
		for _, f := range fields {
			if strings.Contains(strings.ToLower(f), q) {
				return true
			}
		}
		return false
	}
	include := func(cat string) bool {
		return len(want) == 0 || want[cat]
	}

	out := &inventory.Inventory{
		ScanDurationMs: inv.ScanDurationMs,
		ScannedAt:      inv.ScannedAt,
	}
	if include("tools") {
		for _, t := range inv.Tools {
			if matchStr(t.Name, t.ID, t.BinaryPath) {
				out.Tools = append(out.Tools, t)
			}
		}
	}
	if include("models") {
		for _, m := range inv.Models {
			if matchStr(m.Model, m.Provider) {
				out.Models = append(out.Models, m)
			}
		}
	}
	if include("mcp") {
		for _, m := range inv.MCPServers {
			if matchStr(m.Name, m.Command, m.URL, m.Source, m.SourcePath, m.Scope) {
				out.MCPServers = append(out.MCPServers, m)
			}
		}
	}
	if include("instructions") {
		for _, f := range inv.InstructionFiles {
			if matchStr(f.Type, f.Path, f.ProjectName) {
				out.InstructionFiles = append(out.InstructionFiles, f)
			}
		}
	}
	if include("skills") {
		for _, sk := range inv.Skills {
			if matchStr(sk.Name, sk.Description, sk.Source, sk.Path) {
				out.Skills = append(out.Skills, sk)
			}
		}
	}
	if include("memories") {
		for _, m := range inv.Memories {
			if matchStr(m.Name, m.Description, m.Path, m.ProjectName) {
				out.Memories = append(out.Memories, m)
			}
		}
	}
	if include("sensitive") {
		for _, sf := range inv.SensitiveFiles {
			if matchStr(sf.Name, sf.Path, sf.ProjectName, sf.Risk) {
				out.SensitiveFiles = append(out.SensitiveFiles, sf)
			}
		}
	}
	if include("extensions") {
		for _, e := range inv.IDEExtensions {
			if matchStr(e.Name, e.ID, e.Publisher, e.IDE) {
				out.IDEExtensions = append(out.IDEExtensions, e)
			}
		}
	}
	return out, want
}

func countInstalledTools(tools []inventory.ToolInfo) int {
	n := 0
	for _, t := range tools {
		if t.Installed {
			n++
		}
	}
	return n
}
