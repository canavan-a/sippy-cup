package api

import (
	"encoding/json"
	"net/http"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
)

// The app keeps one WebSocket to /v1/ws. Browsers can't set headers on a
// WebSocket, so the first message authenticates:
//
//	→ {"type":"auth","token":"sc_…"}
//	← {"type":"status","lines":[{…}]}      every line's registration, now and on every change
//	← {"type":"message","message":{…}}     a text arrived, or one we sent changed status
//	← {"type":"call","call":{…}}           a call rang, connected or ended
//	                                       (calls in progress are sent on connect)
//	← {"type":"contacts","contacts":[…]}  names for numbers, now and on every change

var upgrader = websocket.Upgrader{
	// Auth is the first message (a bearer token), not a cookie, so another
	// origin can't ride on a signed-in browser.
	CheckOrigin: func(*http.Request) bool { return true },
}

type hub struct {
	mu    sync.Mutex
	conns map[*wsConn]struct{}
}

type wsConn struct {
	ws *websocket.Conn
	mu sync.Mutex
}

func newHub() *hub { return &hub{conns: map[*wsConn]struct{}{}} }

func (w *wsConn) write(msg []byte) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	_ = w.ws.SetWriteDeadline(time.Now().Add(10 * time.Second))
	return w.ws.WriteMessage(websocket.TextMessage, msg)
}

func (h *hub) send(v any) {
	msg, err := json.Marshal(v)
	if err != nil {
		return
	}
	h.mu.Lock()
	list := make([]*wsConn, 0, len(h.conns))
	for w := range h.conns {
		list = append(list, w)
	}
	h.mu.Unlock()
	for _, w := range list {
		if w.write(msg) != nil {
			w.ws.Close()
		}
	}
}

func (a *API) ws(c *gin.Context) {
	conn, err := upgrader.Upgrade(c.Writer, c.Request, nil)
	if err != nil {
		return
	}
	defer conn.Close()
	conn.SetReadLimit(4096)
	_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	var auth struct {
		Type  string `json:"type"`
		Token string `json:"token"`
	}
	if err := conn.ReadJSON(&auth); err != nil {
		// Slow or dropped before it said who it is: not a bad sign-in, so no
		// 4001 (which signs the app out); it just reconnects.
		return
	}
	if auth.Type != "auth" || !a.validSession(auth.Token) {
		_ = conn.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(4001, "unauthorized"))
		return
	}

	w := &wsConn{ws: conn}
	msg, _ := json.Marshal(gin.H{"type": "status", "lines": a.lineInfos()})
	if w.write(msg) != nil {
		return
	}
	if list, err := a.allContacts(); err == nil {
		msg, _ := json.Marshal(gin.H{"type": "contacts", "contacts": list})
		if w.write(msg) != nil {
			return
		}
	}
	// An app opening mid-call (say, from the ringing notification) needs to
	// know about it.
	a.callsMu.Lock()
	for _, lc := range a.liveCalls {
		lc.mu.Lock()
		msg, _ := json.Marshal(gin.H{"type": "call", "call": lc.rec})
		lc.mu.Unlock()
		_ = w.write(msg)
	}
	a.callsMu.Unlock()
	a.hub.mu.Lock()
	a.hub.conns[w] = struct{}{}
	a.hub.mu.Unlock()
	defer func() {
		a.hub.mu.Lock()
		delete(a.hub.conns, w)
		a.hub.mu.Unlock()
	}()

	// Keepalive: ping every 30s; the client must answer within 75s.
	_ = conn.SetReadDeadline(time.Now().Add(75 * time.Second))
	conn.SetPongHandler(func(string) error { return conn.SetReadDeadline(time.Now().Add(75 * time.Second)) })
	done := make(chan struct{})
	defer close(done)
	go func() {
		t := time.NewTicker(30 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-done:
				return
			case <-t.C:
				w.mu.Lock()
				err := conn.WriteControl(websocket.PingMessage, nil, time.Now().Add(10*time.Second))
				w.mu.Unlock()
				if err != nil {
					conn.Close()
					return
				}
			}
		}
	}()
	for {
		if _, _, err := conn.ReadMessage(); err != nil {
			return
		}
		_ = conn.SetReadDeadline(time.Now().Add(75 * time.Second))
	}
}

func (h *hub) size() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.conns)
}
