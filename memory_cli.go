package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strconv"
	"strings"

	"vibecockpit/internal/memory"
	"vibecockpit/internal/provider"
)

// runMemory dispatches the `vibecockpit memory <subcmd>` family. Kept
// in its own file to avoid further bloating main.go now that the CLI
// surface is growing.
//
// Each subcommand is split into its own function that returns an error;
// runMemory does the os.Exit(1) at the top level so the deferred
// idx.Close() inside subcommands actually runs (otherwise gocritic's
// exitAfterDefer fires).
func runMemory(providers []provider.Provider, args []string) {
	if err := dispatchMemory(providers, args); err != nil {
		fmt.Fprintln(os.Stderr, err.Error())
		os.Exit(1)
	}
}

func dispatchMemory(providers []provider.Provider, args []string) error {
	if len(args) == 0 {
		printMemoryUsage()
		return fmt.Errorf("no subcommand")
	}
	idxPath, err := memory.DefaultPath()
	if err != nil {
		return fmt.Errorf("could not resolve memory path: %w", err)
	}

	switch args[0] {
	case "stats":
		return cmdMemoryStats(idxPath)
	case "reindex":
		return cmdMemoryReindex(idxPath, providers)
	case "search":
		return cmdMemorySearch(idxPath, args[1:])
	case "context":
		return cmdMemoryContext(idxPath, args[1:])
	case "export":
		if len(args) < 2 {
			return fmt.Errorf("usage: vibecockpit memory export <path>")
		}
		return cmdMemoryExport(idxPath, args[1])
	case "import":
		if len(args) < 2 {
			return fmt.Errorf("usage: vibecockpit memory import <path>")
		}
		return cmdMemoryImport(idxPath, args[1])
	default:
		printMemoryUsage()
		return fmt.Errorf("unknown subcommand: %q", args[0])
	}
}

func cmdMemoryStats(idxPath string) error {
	idx, err := memory.Open(idxPath)
	if err != nil {
		return fmt.Errorf("open: %w", err)
	}
	defer func() { _ = idx.Close() }()
	st, err := idx.Stats()
	if err != nil {
		return fmt.Errorf("stats: %w", err)
	}
	return json.NewEncoder(os.Stdout).Encode(st)
}

func cmdMemoryReindex(idxPath string, providers []provider.Provider) error {
	idx, err := memory.Open(idxPath)
	if err != nil {
		return fmt.Errorf("open: %w", err)
	}
	defer func() { _ = idx.Close() }()
	fmt.Fprintln(os.Stderr, "Indexing every provider's transcripts (this may take a moment)…")
	run := memory.NewIndexer(idx).IndexAll(context.Background(), providers)
	fmt.Printf("indexed=%d  skipped=%d  removed=%d  errors=%d  duration=%s\n",
		run.Indexed, run.Skipped, run.Removed, run.Errors, run.Duration)
	if run.LastError != "" {
		fmt.Fprintf(os.Stderr, "last error: %s\n", run.LastError)
	}
	return nil
}

func cmdMemorySearch(idxPath string, args []string) error {
	fs := flag.NewFlagSet("memory search", flag.ContinueOnError)
	provFlag := fs.String("provider", "", "comma-separated provider filter (e.g. claude,agy)")
	projFlag := fs.String("project", "", "project name substring filter")
	limitFlag := fs.Int("limit", 20, "maximum results to return")
	jsonFlag := fs.Bool("json", false, "output raw JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() == 0 {
		return fmt.Errorf("usage: vibecockpit memory search [--provider X] [--project Y] [--limit N] [--json] <query>")
	}
	query := strings.Join(fs.Args(), " ")

	idx, err := memory.Open(idxPath)
	if err != nil {
		return fmt.Errorf("open: %w", err)
	}
	defer func() { _ = idx.Close() }()

	opts := memory.SearchOpts{Limit: *limitFlag}
	if *provFlag != "" {
		opts.Providers = strings.Split(*provFlag, ",")
	}
	if *projFlag != "" {
		opts.ProjectLike = "%" + *projFlag + "%"
	}
	results, err := idx.Search(query, opts)
	if err != nil {
		return fmt.Errorf("search: %w", err)
	}
	if *jsonFlag {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(results)
	}
	if len(results) == 0 {
		fmt.Println("No matches found.")
		return nil
	}
	for _, r := range results {
		snip := strings.ReplaceAll(r.Snippet, "\n", " ")
		if cliColorEnabled() {
			snip = strings.NewReplacer("<mark>", "\x1b[38;2;129;140;248;1m", "</mark>", "\x1b[0m").Replace(snip)
		} else {
			snip = strings.NewReplacer("<mark>", "[", "</mark>", "]").Replace(snip)
		}
		fmt.Printf("%s %-10s %-20s  %s idx=%d (%s)\n  %s\n\n",
			styleDim("["+r.Modified.Format("2006-01-02 15:04")+"]"),
			styleProvider(r.Provider), styleBold(r.ProjectName),
			styleDim("id="+r.SessionID), r.MessageIdx, r.MessageRole, strings.TrimSpace(snip))
	}
	return nil
}

func cmdMemoryContext(idxPath string, args []string) error {
	fs := flag.NewFlagSet("memory context", flag.ContinueOnError)
	windowFlag := fs.Int("window", 3, "messages on each side of center (max 50)")
	jsonFlag := fs.Bool("json", false, "output raw JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() < 2 {
		return fmt.Errorf("usage: vibecockpit memory context [--window N] [--json] <session-id> <message-idx>")
	}
	sessionID := fs.Arg(0)
	center, err := strconv.Atoi(fs.Arg(1))
	if err != nil {
		return fmt.Errorf("invalid message-idx %q: %w", fs.Arg(1), err)
	}

	idx, err := memory.Open(idxPath)
	if err != nil {
		return fmt.Errorf("open: %w", err)
	}
	defer func() { _ = idx.Close() }()

	msgs, err := idx.Context(sessionID, center, *windowFlag)
	if err != nil {
		return fmt.Errorf("context: %w", err)
	}
	if *jsonFlag {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(msgs)
	}
	if len(msgs) == 0 {
		fmt.Println("No messages found for that session/index.")
		return nil
	}
	for _, m := range msgs {
		marker := " "
		if m.IsCenter {
			marker = ">"
		}
		fmt.Printf("%s [#%d %s %s]\n%s\n\n", marker, m.Idx, m.Role, m.Timestamp, strings.TrimSpace(m.Content))
	}
	return nil
}

func cmdMemoryExport(idxPath, dest string) error {
	idx, err := memory.Open(idxPath)
	if err != nil {
		return fmt.Errorf("open: %w", err)
	}
	defer func() { _ = idx.Close() }()
	if err := idx.Export(dest); err != nil {
		return fmt.Errorf("export: %w", err)
	}
	fi, _ := os.Stat(dest)
	var size int64
	if fi != nil {
		size = fi.Size()
	}
	fmt.Printf("Exported %s (%d bytes)\n", dest, size)
	return nil
}

func cmdMemoryImport(idxPath, src string) error {
	idx, err := memory.Open(idxPath)
	if err != nil {
		return fmt.Errorf("open: %w", err)
	}
	defer func() { _ = idx.Close() }()
	added, err := idx.Import(src)
	if err != nil {
		return fmt.Errorf("import: %w", err)
	}
	fmt.Printf("Imported %s (%d new sessions; existing entries kept as-is)\n", src, added)
	return nil
}

func printMemoryUsage() {
	fmt.Fprintln(os.Stderr, `Usage:
  vibecockpit memory stats
  vibecockpit memory reindex
  vibecockpit memory search [--provider X] [--project Y] [--limit N] [--json] <query>
  vibecockpit memory context [--window N] [--json] <session-id> <message-idx>
  vibecockpit memory export <path>     # snapshot to a file (e.g. for moving to another machine)
  vibecockpit memory import <path>     # merge another machine's memory.db (local entries kept on conflict)`)
}
