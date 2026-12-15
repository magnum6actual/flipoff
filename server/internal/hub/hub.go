// Package hub manages the WebSocket connections of displays (Apple TVs,
// browsers) and admin pages, fans engine events out to them, answers clock
// sync pings, and forwards remote-control commands to the engine.
//
// Protocol (JSON text frames):
//
//	server → client  {"type":"welcome","server":{...},"clientId":"..."}
//	server → client  {"type":"show",...}      engine.ShowEvent
//	server → client  {"type":"status",...}    engine.StatusEvent
//	server → client  {"type":"pong","t0":<client ms>,"server":<server ms>}
//	client → server  {"type":"hello","id":"...","name":"Living Room","platform":"tvOS","role":"display"}
//	client → server  {"type":"ping","t0":<client ms>}
//	client → server  {"type":"command","action":"next|prev|pause|resume|toggle"}
package hub

import (
	"context"
	"encoding/json"
	"log"
	"net"
	"net/http"
	"sort"
	"sync"
	"time"

	"github.com/coder/websocket"

	"github.com/cardboardbox-io/clatterbox/server/internal/engine"
	"github.com/cardboardbox-io/clatterbox/server/internal/store"
)

// ProtocolVersion is bumped on incompatible protocol changes.
const ProtocolVersion = 1

// ServerInfo identifies this server to clients.
type ServerInfo struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Version  string `json:"version"`
	Protocol int    `json:"protocol"`
}

// ClientInfo describes a connected client for the admin page.
type ClientInfo struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Platform  string    `json:"platform"`
	Role      string    `json:"role"`
	Addr      string    `json:"addr"`
	Connected time.Time `json:"connected"`
	RTTMillis float64   `json:"rttMs"`
}

// Hub is safe for concurrent use.
type Hub struct {
	Engine *engine.Engine
	info   func() ServerInfo

	mu      sync.Mutex
	clients map[*client]struct{}
}

type client struct {
	send chan []byte
	conn *websocket.Conn
	stop context.CancelFunc

	mu   sync.Mutex
	info ClientInfo
}

// New creates a hub. info is called whenever a welcome is sent.
func New(info func() ServerInfo) *Hub {
	return &Hub{info: info, clients: map[*client]struct{}{}}
}

// Broadcast sends v (JSON-encoded) to every client. It never blocks: a client
// that cannot keep up is disconnected and will reconnect.
func (h *Hub) Broadcast(v any) {
	raw, err := json.Marshal(v)
	if err != nil {
		log.Printf("hub: marshal: %v", err)
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for c := range h.clients {
		select {
		case c.send <- raw:
		default:
			c.stop()
		}
	}
}

// Rewelcome re-sends server info (e.g. after a rename) to everyone.
func (h *Hub) Rewelcome() {
	h.Broadcast(map[string]any{"type": "welcome", "server": h.info()})
}

// Clients lists connected clients, displays first.
func (h *Hub) Clients() []ClientInfo {
	h.mu.Lock()
	out := make([]ClientInfo, 0, len(h.clients))
	for c := range h.clients {
		c.mu.Lock()
		out = append(out, c.info)
		c.mu.Unlock()
	}
	h.mu.Unlock()
	sort.Slice(out, func(i, j int) bool {
		if out[i].Role != out[j].Role {
			return out[i].Role == "display"
		}
		return out[i].Connected.Before(out[j].Connected)
	})
	return out
}

// ServeHTTP upgrades the request to a WebSocket.
func (h *Hub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	conn, err := websocket.Accept(w, r, nil) // same-origin check for browsers; native clients send no Origin
	if err != nil {
		return
	}
	conn.SetReadLimit(64 << 10)
	ctx, cancel := context.WithCancel(r.Context())
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	c := &client{
		send: make(chan []byte, 32),
		conn: conn,
		stop: cancel,
		info: ClientInfo{ID: store.NewID(), Name: "Unknown", Role: "pending", Addr: host, Connected: time.Now()},
	}

	// Register before taking the snapshot so no event can fall in between;
	// clients ignore events whose seq is older than one they already have.
	h.mu.Lock()
	h.clients[c] = struct{}{}
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		delete(h.clients, c)
		h.mu.Unlock()
		cancel()
		conn.CloseNow()
	}()

	c.enqueue(map[string]any{"type": "welcome", "server": h.info(), "clientId": c.info.ID})
	if h.Engine != nil {
		c.enqueue(h.Engine.Current())
	}

	go c.writeLoop(ctx)
	for {
		_, raw, err := conn.Read(ctx)
		if err != nil {
			return
		}
		h.handle(c, raw)
	}
}

type inbound struct {
	Type     string `json:"type"`
	T0       int64  `json:"t0"`
	Action   string `json:"action"`
	ID       string `json:"id"`
	Name     string `json:"name"`
	Platform string `json:"platform"`
	Role     string `json:"role"`
}

func (h *Hub) handle(c *client, raw []byte) {
	var m inbound
	if err := json.Unmarshal(raw, &m); err != nil {
		return
	}
	switch m.Type {
	case "ping":
		c.enqueue(map[string]any{"type": "pong", "t0": m.T0, "server": time.Now().UnixMilli()})
	case "hello":
		c.mu.Lock()
		if m.ID != "" && len(m.ID) <= 64 {
			c.info.ID = m.ID
		}
		if m.Name != "" && len(m.Name) <= 64 {
			c.info.Name = m.Name
		}
		if len(m.Platform) <= 32 {
			c.info.Platform = m.Platform
		}
		if m.Role == "admin" || m.Role == "display" {
			c.info.Role = m.Role
		}
		c.mu.Unlock()
	case "command":
		if h.Engine != nil {
			h.Engine.Command(m.Action)
		}
	}
}

func (c *client) enqueue(v any) {
	raw, err := json.Marshal(v)
	if err != nil {
		return
	}
	select {
	case c.send <- raw:
	default:
		c.stop()
	}
}

func (c *client) writeLoop(ctx context.Context) {
	ping := time.NewTicker(10 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case raw := <-c.send:
			wctx, cancel := context.WithTimeout(ctx, 5*time.Second)
			err := c.conn.Write(wctx, websocket.MessageText, raw)
			cancel()
			if err != nil {
				c.stop()
				return
			}
		case <-ping.C:
			go func() {
				pctx, cancel := context.WithTimeout(ctx, 5*time.Second)
				defer cancel()
				start := time.Now()
				if err := c.conn.Ping(pctx); err != nil {
					c.stop()
					return
				}
				c.mu.Lock()
				c.info.RTTMillis = float64(time.Since(start).Microseconds()) / 1000
				c.mu.Unlock()
			}()
		}
	}
}
