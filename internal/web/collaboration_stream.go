package web

import (
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"vibecockpit/internal/collaboration"
)

const collaborationStreamBuffer = 128

// collaborationHub is intentionally small: SQLite is authoritative and the
// hub only delivers low-latency hints. A client that disconnects or overruns
// its buffer can reconnect with its last sequence and replay from the store.
type collaborationHub struct {
	mu      sync.Mutex
	clients map[*collaborationClient]struct{}
	closed  bool
}

type collaborationClient struct {
	conversationID string
	events         chan collaboration.Event
	done           chan struct{}
	once           sync.Once
}

func newCollaborationHub() *collaborationHub {
	return &collaborationHub{clients: make(map[*collaborationClient]struct{})}
}

func (h *collaborationHub) add(conversationID string) *collaborationClient {
	c := &collaborationClient{
		conversationID: conversationID,
		events:         make(chan collaboration.Event, collaborationStreamBuffer),
		done:           make(chan struct{}),
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		c.close()
		return c
	}
	h.clients[c] = struct{}{}
	return c
}

func (h *collaborationHub) remove(c *collaborationClient) {
	if c == nil {
		return
	}
	h.mu.Lock()
	delete(h.clients, c)
	h.mu.Unlock()
	c.close()
}

func (h *collaborationHub) publish(event collaboration.Event) {
	if event.ID == "" {
		return
	}
	h.mu.Lock()
	deferred := make([]*collaborationClient, 0)
	for client := range h.clients {
		if client.conversationID != "" && client.conversationID != event.ConversationID {
			continue
		}
		select {
		case client.events <- event:
		default:
			delete(h.clients, client)
			deferred = append(deferred, client)
		}
	}
	h.mu.Unlock()
	for _, client := range deferred {
		client.close()
	}
}

func (h *collaborationHub) close() {
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return
	}
	h.closed = true
	clients := make([]*collaborationClient, 0, len(h.clients))
	for client := range h.clients {
		clients = append(clients, client)
	}
	h.clients = make(map[*collaborationClient]struct{})
	h.mu.Unlock()
	for _, client := range clients {
		client.close()
	}
}

func (c *collaborationClient) close() {
	c.once.Do(func() { close(c.done) })
}

func collaborationOriginAllowed(req *http.Request) bool {
	origin := req.Header.Get("Origin")
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	return err == nil && u.Host == req.Host
}

func (s *server) publishCollaboration(event collaboration.Event) {
	if s.collabHub != nil {
		s.collabHub.publish(event)
	}
}

func (s *server) handleCollaborationStream(w http.ResponseWriter, r *http.Request) {
	if !s.collaborationReady(w) {
		return
	}
	conversationID := r.URL.Query().Get("conversationId")
	if conversationID != "" {
		if _, _, err := s.collab.GetConversation(conversationID, localActorID); err != nil {
			http.Error(w, "conversation not found", http.StatusNotFound)
			return
		}
	}
	after, err := strconv.ParseInt(r.URL.Query().Get("after"), 10, 64)
	if err != nil || after < 0 {
		after = 0
	}

	upgrader := websocket.Upgrader{
		ReadBufferSize:  4096,
		WriteBufferSize: 4096,
		CheckOrigin:     collaborationOriginAllowed,
	}
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close()

	client := s.collabHub.add(conversationID)
	defer s.collabHub.remove(client)

	replay, err := s.collab.Replay(after, conversationID, localActorID, 500)
	if err != nil {
		_ = conn.WriteJSON(map[string]any{"kind": "collaboration.error", "error": err.Error()})
		return
	}
	for _, event := range replay {
		if err := conn.WriteJSON(event); err != nil {
			return
		}
	}

	writeDone := make(chan struct{})
	defer close(writeDone)
	go func() {
		ticker := time.NewTicker(25 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case event := <-client.events:
				if err := conn.WriteJSON(event); err != nil {
					return
				}
			case <-ticker.C:
				if err := conn.WriteControl(websocket.PingMessage, []byte("collaboration"), time.Now().Add(5*time.Second)); err != nil {
					return
				}
			case <-client.done:
				return
			case <-writeDone:
				return
			}
		}
	}()

	_ = conn.SetReadDeadline(time.Now().Add(60 * time.Second))
	conn.SetPongHandler(func(string) error {
		return conn.SetReadDeadline(time.Now().Add(60 * time.Second))
	})
	for {
		if _, _, err := conn.ReadMessage(); err != nil {
			return
		}
	}
}
