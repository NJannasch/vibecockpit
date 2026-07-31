package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"vibecockpit/internal/config"
	"vibecockpit/internal/terminal"
)

func TestRegisterRoutesTerminalContracts(t *testing.T) {
	s := &server{cfg: config.Default(), terminals: terminal.New(1)}
	mux := http.NewServeMux()
	s.registerRoutes(mux)

	list := httptest.NewRecorder()
	mux.ServeHTTP(list, httptest.NewRequest(http.MethodGet, "/api/terminals", nil))
	if list.Code != http.StatusOK || !strings.Contains(list.Body.String(), `"terminals"`) {
		t.Fatalf("terminal list response = %d %s", list.Code, list.Body.String())
	}

	invalid := httptest.NewRecorder()
	mux.ServeHTTP(invalid, httptest.NewRequest(http.MethodPost, "/api/terminals", strings.NewReader(`{}`)))
	if invalid.Code != http.StatusBadRequest {
		t.Fatalf("invalid terminal create status = %d, want 400", invalid.Code)
	}
}

func TestRegisterRoutesUnavailableBehaviorContract(t *testing.T) {
	s := &server{cfg: config.Default(), terminals: terminal.New(1)}
	mux := http.NewServeMux()
	s.registerRoutes(mux)
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/behavior/status", nil))
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"available":false`) {
		t.Fatalf("behavior unavailable response = %d %s", response.Code, response.Body.String())
	}
}

func TestServerCloseIsIdempotent(t *testing.T) {
	s := &server{terminals: terminal.New(1)}
	if err := s.Close(); err != nil {
		t.Fatalf("first Close() error = %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("second Close() error = %v", err)
	}
}

func TestNewServerBuildsHandlerWithoutBinding(t *testing.T) {
	handler, closeServer, err := NewServer(config.Default(), nil, StartOpts{Version: "test"})
	if err != nil {
		t.Fatalf("NewServer() error = %v", err)
	}
	defer closeServer()
	response := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/api/terminals", nil)
	request.RemoteAddr = "127.0.0.1:1234"
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"terminals"`) {
		t.Fatalf("NewServer terminal response = %d %s", response.Code, response.Body.String())
	}
}
