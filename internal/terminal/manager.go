package terminal

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/creack/pty"
	"github.com/gorilla/websocket"

	"vibecockpit/internal/config"
	"vibecockpit/internal/provider"
)

const (
	defaultRows = 32
	defaultCols = 120
	outputLimit = 64 * 1024
)

type Info struct {
	ID          string    `json:"id"`
	Name        string    `json:"name,omitempty"`
	Provider    string    `json:"provider"`
	SessionID   string    `json:"sessionId"`
	ProjectName string    `json:"projectName,omitempty"`
	ProjectPath string    `json:"projectPath,omitempty"`
	Host        string    `json:"host,omitempty"`
	State       string    `json:"state"`
	StartedAt   time.Time `json:"startedAt"`
	EndedAt     time.Time `json:"endedAt,omitempty"`
	ExitCode    int       `json:"exitCode,omitempty"`
	Attached    bool      `json:"attached"`
	Unread      bool      `json:"unread"`
}

type AuditEvent struct {
	Kind string
	Info Info
}

type Manager struct {
	mu        sync.Mutex
	terminals map[string]*session
	order     []string
	max       int
	onEvent   func(AuditEvent)
}

type session struct {
	mu         sync.Mutex
	info       Info
	cmd        *exec.Cmd
	ptmx       *os.File
	output     []byte
	client     *client
	terminated bool
	onEvent    func(AuditEvent)
}

type client struct {
	conn *websocket.Conn
	out  chan []byte
	done chan struct{}
	once sync.Once
}

func New(max int) *Manager {
	if max < 1 {
		max = 8
	}
	return &Manager{terminals: make(map[string]*session), max: max}
}

func (m *Manager) SetEventHandler(handler func(AuditEvent)) {
	m.mu.Lock()
	m.onEvent = handler
	m.mu.Unlock()
}

func (m *Manager) emit(kind string, info Info) {
	m.mu.Lock()
	handler := m.onEvent
	m.mu.Unlock()
	if handler != nil {
		handler(AuditEvent{Kind: kind, Info: info})
	}
}

func (m *Manager) Open(prov provider.Provider, sess provider.Session, cfg *config.Config) (Info, error) {
	m.mu.Lock()
	if len(m.terminals) >= m.max {
		m.mu.Unlock()
		return Info{}, fmt.Errorf("terminal limit reached (%d)", m.max)
	}
	m.mu.Unlock()

	bin, args := prov.ResumeCommand(sess)
	if bin == "" {
		return Info{}, errors.New("provider returned an empty resume command")
	}
	resolved, err := resolveBinary(cfg, prov.Name(), bin)
	if err != nil {
		return Info{}, err
	}
	cmd := exec.Command(resolved, args...)
	if filepath.Base(resolved) != "ssh" && filepath.IsAbs(sess.ProjectPath) {
		if st, statErr := os.Stat(sess.ProjectPath); statErr != nil || !st.IsDir() {
			if statErr != nil {
				return Info{}, fmt.Errorf("session project directory unavailable: %w", statErr)
			}
			return Info{}, fmt.Errorf("session project path is not a directory: %s", sess.ProjectPath)
		}
		cmd.Dir = sess.ProjectPath
	}
	cmd.Env = launchEnv(cfg, resolved)

	ptmx, err := pty.StartWithSize(cmd, &pty.Winsize{Rows: defaultRows, Cols: defaultCols})
	if err != nil {
		return Info{}, fmt.Errorf("start terminal: %w", err)
	}
	id, err := randomID()
	if err != nil {
		_ = ptmx.Close()
		_ = cmd.Process.Kill()
		return Info{}, err
	}
	now := time.Now()
	t := &session{
		cmd:     cmd,
		ptmx:    ptmx,
		onEvent: func(event AuditEvent) { m.emit(event.Kind, event.Info) },
		info: Info{
			ID: id, Provider: prov.Name(), SessionID: sess.ID,
			ProjectName: sess.ProjectName, ProjectPath: sess.ProjectPath,
			Host: commandHost(resolved, args), State: "running", StartedAt: now,
		},
	}
	m.mu.Lock()
	m.terminals[id] = t
	m.order = append(m.order, id)
	m.mu.Unlock()
	go t.readLoop()
	go t.wait()
	info := t.snapshot()
	m.emit("open", info)
	return info, nil
}

func (m *Manager) List() []Info {
	m.mu.Lock()
	items := make([]*session, 0, len(m.order))
	for _, id := range m.order {
		if t := m.terminals[id]; t != nil {
			items = append(items, t)
		}
	}
	m.mu.Unlock()
	out := make([]Info, 0, len(items))
	for _, t := range items {
		out = append(out, t.snapshot())
	}
	return out
}

func (m *Manager) Get(id string) (Info, bool) {
	m.mu.Lock()
	t, ok := m.terminals[id]
	m.mu.Unlock()
	if !ok {
		return Info{}, false
	}
	return t.snapshot(), true
}

func (m *Manager) Close(id string, terminate bool) bool {
	m.mu.Lock()
	t, ok := m.terminals[id]
	if terminate && ok {
		delete(m.terminals, id)
		m.removeOrderLocked(id)
	}
	m.mu.Unlock()
	if !ok {
		return false
	}
	t.stop(terminate)
	m.emit("close", t.snapshot())
	return true
}

func (m *Manager) Rename(id, name string) (Info, bool) {
	name = strings.TrimSpace(name)
	if len([]rune(name)) > 80 {
		name = string([]rune(name)[:80])
	}
	m.mu.Lock()
	t, ok := m.terminals[id]
	m.mu.Unlock()
	if !ok {
		return Info{}, false
	}
	t.mu.Lock()
	t.info.Name = name
	info := t.info
	t.mu.Unlock()
	return info, true
}

func (m *Manager) Move(id string, delta int) bool {
	if delta == 0 {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	idx := -1
	for i, item := range m.order {
		if item == id {
			idx = i
			break
		}
	}
	next := idx + delta
	if idx < 0 || next < 0 || next >= len(m.order) {
		return false
	}
	m.order[idx], m.order[next] = m.order[next], m.order[idx]
	return true
}

func (m *Manager) removeOrderLocked(id string) {
	for i, item := range m.order {
		if item == id {
			m.order = append(m.order[:i], m.order[i+1:]...)
			return
		}
	}
}

func (m *Manager) CloseAll() {
	m.mu.Lock()
	items := make([]*session, 0, len(m.terminals))
	for id, t := range m.terminals {
		delete(m.terminals, id)
		items = append(items, t)
	}
	m.order = nil
	m.mu.Unlock()
	for _, t := range items {
		t.stop(true)
		m.emit("close", t.snapshot())
	}
}

func (m *Manager) ServeWebSocket(w http.ResponseWriter, r *http.Request, id string) {
	m.mu.Lock()
	t := m.terminals[id]
	m.mu.Unlock()
	if t == nil {
		http.NotFound(w, r)
		return
	}
	upgrader := websocket.Upgrader{
		ReadBufferSize:  4096,
		WriteBufferSize: 4096,
		CheckOrigin: func(req *http.Request) bool {
			origin := req.Header.Get("Origin")
			if origin == "" {
				return true
			}
			u, err := url.Parse(origin)
			return err == nil && u.Host == req.Host
		},
	}
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	c, replay := t.attach(conn)
	defer t.detach(c)

	writerDone := make(chan struct{})
	defer close(writerDone)
	go func() {
		if len(replay) > 0 {
			_ = conn.WriteMessage(websocket.BinaryMessage, replay)
		}
		for {
			select {
			case data := <-c.out:
				if err := conn.WriteMessage(websocket.BinaryMessage, data); err != nil {
					return
				}
			case <-c.done:
				return
			case <-writerDone:
				return
			}
		}
	}()

	for {
		messageType, data, err := conn.ReadMessage()
		if err != nil {
			return
		}
		if messageType == websocket.TextMessage {
			if !t.handleControl(data) {
				_, _ = t.ptmx.Write(data)
			}
		} else if messageType == websocket.BinaryMessage {
			_, _ = t.ptmx.Write(data)
		}
	}
}

func (t *session) attach(conn *websocket.Conn) (*client, []byte) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.client != nil {
		t.client.close()
	}
	c := &client{conn: conn, out: make(chan []byte, 32), done: make(chan struct{})}
	t.client = c
	t.info.Attached = true
	t.info.Unread = false
	return c, append([]byte(nil), t.output...)
}

func (t *session) detach(c *client) {
	t.mu.Lock()
	if t.client == c {
		t.client = nil
		t.info.Attached = false
	}
	t.mu.Unlock()
	c.close()
}

func (t *session) handleControl(data []byte) bool {
	var msg struct {
		Type string `json:"type"`
		Data string `json:"data"`
		Rows uint16 `json:"rows"`
		Cols uint16 `json:"cols"`
	}
	if json.Unmarshal(data, &msg) != nil || msg.Type == "" {
		return false
	}
	switch msg.Type {
	case "input":
		_, _ = t.ptmx.Write([]byte(msg.Data))
	case "resize":
		if msg.Rows > 0 && msg.Cols > 0 {
			_ = pty.Setsize(t.ptmx, &pty.Winsize{Rows: msg.Rows, Cols: msg.Cols})
		}
	case "terminate":
		t.stop(true)
	default:
		return false
	}
	return true
}

func (t *session) readLoop() {
	buf := make([]byte, 8192)
	for {
		n, err := t.ptmx.Read(buf)
		if n > 0 {
			t.mu.Lock()
			t.output = append(t.output, buf[:n]...)
			if len(t.output) > outputLimit {
				t.output = append([]byte(nil), t.output[len(t.output)-outputLimit:]...)
			}
			if t.client == nil {
				t.info.Unread = true
			}
			c := t.client
			t.mu.Unlock()
			if c != nil {
				select {
				case c.out <- append([]byte(nil), buf[:n]...):
				default:
				}
			}
		}
		if err != nil {
			return
		}
	}
}

func (t *session) wait() {
	err := t.cmd.Wait()
	t.mu.Lock()
	t.info.State = "exited"
	t.info.EndedAt = time.Now()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			t.info.ExitCode = exitErr.ExitCode()
		} else {
			t.info.ExitCode = 1
		}
	}
	info := t.info
	handler := t.onEvent
	t.mu.Unlock()
	_ = t.ptmx.Close()
	if handler != nil {
		handler(AuditEvent{Kind: "exit", Info: info})
	}
}

func (t *session) stop(terminate bool) {
	t.mu.Lock()
	if terminate && t.cmd.Process != nil {
		_ = t.cmd.Process.Kill()
	}
	c := t.client
	t.client = nil
	t.info.Attached = false
	t.mu.Unlock()
	if c != nil {
		c.close()
	}
	if terminate {
		_ = t.ptmx.Close()
	}
}

func (t *session) snapshot() Info {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.info
}

func (c *client) close() {
	c.once.Do(func() { close(c.done); _ = c.conn.Close() })
}

func resolveBinary(cfg *config.Config, providerName, bin string) (string, error) {
	if filepath.IsAbs(bin) {
		return bin, nil
	}
	if cfg != nil {
		if configured := cfg.ProviderPaths[providerName]; configured != "" {
			configured = expandHome(configured)
			if st, err := os.Stat(configured); err == nil && !st.IsDir() {
				return configured, nil
			}
		}
	}
	resolved, err := exec.LookPath(bin)
	if err != nil {
		return "", fmt.Errorf("could not find %q in PATH", bin)
	}
	return resolved, nil
}

func launchEnv(cfg *config.Config, bin string) []string {
	env := os.Environ()
	if cfg == nil || len(cfg.ExtraPath) == 0 {
		return env
	}
	var paths []string
	for _, p := range cfg.ExtraPath {
		paths = append(paths, expandHome(p))
	}
	paths = append(paths, filepath.Dir(bin))
	prefix := strings.Join(paths, string(os.PathListSeparator))
	for i, value := range env {
		if strings.HasPrefix(value, "PATH=") {
			env[i] = "PATH=" + prefix + string(os.PathListSeparator) + value[5:]
			return env
		}
	}
	return append(env, "PATH="+prefix)
}

func expandHome(path string) string {
	if strings.HasPrefix(path, "~/") {
		home, _ := os.UserHomeDir()
		return filepath.Join(home, path[2:])
	}
	return path
}

func commandHost(bin string, args []string) string {
	if filepath.Base(bin) != "ssh" {
		return "local"
	}
	for _, arg := range args {
		if strings.Contains(arg, "@") && !strings.HasPrefix(arg, "-") {
			return arg
		}
	}
	return "remote"
}

func randomID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return "term-" + hex.EncodeToString(b[:]), nil
}
