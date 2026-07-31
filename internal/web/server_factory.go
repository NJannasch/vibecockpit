package web

import (
	"context"
	"io/fs"
	"net/http"

	"time"
	"vibecockpit/internal/audit"
	"vibecockpit/internal/chat"
	"vibecockpit/internal/config"
	"vibecockpit/internal/harness"
	"vibecockpit/internal/provider"
	"vibecockpit/internal/scanner"
	"vibecockpit/internal/scheduler"
	"vibecockpit/internal/terminal"
)

func newServerState(cfg *config.Config, providers []provider.Provider, opts StartOpts) *server {
	if cfg == nil {
		cfg = config.Default()
	}
	ctx, cancel := context.WithCancel(context.Background())
	isDemo := len(providers) == 1 && providers[0].Name() == "demo"
	s := &server{ctx: ctx, cancel: cancel, cfg: cfg, providers: providers, version: opts.Version, cacheTTL: 10 * time.Second, inventoryTTL: 60 * time.Second, demoMode: isDemo, bindAddr: opts.Bind, authToken: opts.Token, auditLog: audit.NewLogger(), sessionCache: newScanCache(providers, ctx), scheduler: scheduler.New(cfg), chatMgr: chat.NewManager(cfg), ghSync: harness.NewGitHubSync(cfg), dispatcher: harness.NewDispatcher(cfg), webhooks: harness.NewWebhookReceiver(cfg), terminals: terminal.New(8), lastSeenAgents: make(map[string]string), secretScanner: func() *scanner.Scanner {
		if cfg.EnableScanner {
			return scanner.New(providers, scanner.Config{SkipRules: cfg.ScanSkipRules, ExtraHints: cfg.ScanExtraHints})
		}
		return nil
	}()}
	s.terminals.SetEventHandler(func(event terminal.AuditEvent) {
		s.auditLog.Log("terminal."+event.Kind, map[string]any{"initiator": "web", "terminal": event.Info}, nil, 1)
	})
	return s
}

// NewServer constructs the application handler without binding a listener or
// starting background loops. It is intended for embedding and HTTP contract
// tests; Start adds production lifecycle and network binding around the same
// server state.
func NewServer(cfg *config.Config, providers []provider.Provider, opts StartOpts) (http.Handler, func() error, error) {
	s := newServerState(cfg, providers, opts)
	mux := http.NewServeMux()
	s.registerRoutes(mux)
	sub, err := fs.Sub(staticFiles, "static")
	if err != nil {
		return nil, nil, err
	}
	mux.Handle("/", spaHandler(http.FS(sub)))
	return bearerAuthMiddleware(opts.Token, mux), s.Close, nil
}
