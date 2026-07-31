package web

import (
	"io/fs"
	"net/http"

	"vibecockpit/internal/audit"
	"vibecockpit/internal/chat"
	"vibecockpit/internal/config"
	"vibecockpit/internal/harness"
	"vibecockpit/internal/provider"
	"vibecockpit/internal/scheduler"
	"vibecockpit/internal/terminal"
)

// NewServer constructs the application handler without binding a listener or
// starting background loops. It is intended for embedding and HTTP contract
// tests; Start adds production lifecycle and network binding around the same
// server state.
func NewServer(cfg *config.Config, providers []provider.Provider, opts StartOpts) (http.Handler, func() error, error) {
	if cfg == nil {
		cfg = config.Default()
	}
	s := &server{
		cfg:            cfg,
		providers:      providers,
		version:        opts.Version,
		bindAddr:       opts.Bind,
		authToken:      opts.Token,
		auditLog:       audit.NewLogger(),
		sessionCache:   newScanCache(providers),
		scheduler:      scheduler.New(cfg),
		chatMgr:        chat.NewManager(cfg),
		ghSync:         harness.NewGitHubSync(cfg),
		dispatcher:     harness.NewDispatcher(cfg),
		webhooks:       harness.NewWebhookReceiver(cfg),
		terminals:      terminal.New(8),
		lastSeenAgents: make(map[string]string),
	}
	mux := http.NewServeMux()
	s.registerRoutes(mux)
	sub, err := fs.Sub(staticFiles, "static")
	if err != nil {
		return nil, nil, err
	}
	mux.Handle("/", spaHandler(http.FS(sub)))
	return bearerAuthMiddleware(opts.Token, mux), s.Close, nil
}
