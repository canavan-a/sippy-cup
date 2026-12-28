package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"main/config"
	"main/database"
	"main/voip"
)

type fakeLine struct {
	mu   sync.Mutex
	sent []string
	fail error
}

func (f *fakeLine) State() voip.State { return voip.State{Status: "registered"} }

func (f *fakeLine) SendText(_ context.Context, to, body string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, to+": "+body)
	return f.fail
}

func (f *fakeLine) Dial(string, []byte, func(*voip.Call)) (*voip.Call, error) {
	return nil, errors.New("not in tests")
}

func (f *fakeLine) MediaIP() string { return "127.0.0.1" }

func (f *fakeLine) SecureMedia() bool { return false }

const (
	line1 = "+15185953475"
	line2 = "+15185550142"
)

func setup(t *testing.T) (*API, *httptest.Server, *fakeLine) {
	t.Helper()
	dir := t.TempDir()
	db, err := database.Connect(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	// Two numbers: tests use the first unless they say otherwise.
	line := &fakeLine{}
	lines := []*PhoneLine{{ID: line1, Name: "Personal", SIP: line}, {ID: line2, Name: "Work", SIP: &fakeLine{}}}
	a := New(db, config.Config{RootPassword: "correct horse", DataDir: dir, VoIPms: config.VoIPms{WebhookSecret: testHookSecret}}, lines, slog.New(slog.NewTextHandler(io.Discard, nil)))
	srv := httptest.NewServer(a.Handler())
	t.Cleanup(srv.Close)
	return a, srv, line
}

func call(t *testing.T, srv *httptest.Server, method, path, token string, body any, out any) int {
	t.Helper()
	var r io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		r = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, srv.URL+path, r)
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if out != nil {
		_ = json.NewDecoder(res.Body).Decode(out)
	}
	return res.StatusCode
}

func login(t *testing.T, srv *httptest.Server) string {
	t.Helper()
	var out struct{ Token string }
	if code := call(t, srv, "POST", "/v1/login", "", map[string]string{"password": "correct horse"}, &out); code != 200 {
		t.Fatalf("login: %d", code)
	}
	return out.Token
}

func TestLogin(t *testing.T) {
	_, srv, _ := setup(t)
	if code := call(t, srv, "POST", "/v1/login", "", map[string]string{"password": "nope"}, nil); code != 401 {
		t.Fatalf("wrong password: %d", code)
	}
	if code := call(t, srv, "GET", "/v1/threads", "", nil, nil); code != 401 {
		t.Fatalf("no token: %d", code)
	}
	tok := login(t, srv)
	if code := call(t, srv, "GET", "/v1/threads", tok, nil, nil); code != 200 {
		t.Fatalf("with token: %d", code)
	}
	call(t, srv, "POST", "/v1/logout", tok, nil, nil)
	if code := call(t, srv, "GET", "/v1/threads", tok, nil, nil); code != 401 {
		t.Fatalf("after logout: %d", code)
	}
}

func TestTexts(t *testing.T) {
	a, srv, line := setup(t)
	tok := login(t, srv)

	a.TextReceived(line1, "+15185550001", "hey", "call-1")
	a.TextReceived(line1, "+15185550001", "hey", "call-1") // retransmit
	a.now = func() time.Time { return time.Now().UTC().Add(time.Second) }
	a.TextReceived(line1, "+15185550002", "other", "call-2")

	var threads struct {
		Threads []threadSummary
	}
	call(t, srv, "GET", "/v1/threads", tok, nil, &threads)
	if len(threads.Threads) != 2 || threads.Threads[0].Peer != "+15185550002" || threads.Threads[1].Unread != 1 {
		t.Fatalf("threads: %+v", threads.Threads)
	}

	// Sending: any spelling of the number lands in the same thread.
	a.now = func() time.Time { return time.Now().UTC().Add(2 * time.Second) }
	var sent struct{ Message database.Message }
	if code := call(t, srv, "POST", "/v1/threads/518-555-0001", tok, map[string]string{"body": "  hi back "}, &sent); code != 200 {
		t.Fatalf("send: %d", code)
	}
	if sent.Message.Status != database.StatusSending || sent.Message.Body != "hi back" {
		t.Fatalf("sent: %+v", sent.Message)
	}
	waitFor(t, func() bool {
		var m database.Message
		a.db.First(&m, "id = ?", sent.Message.ID)
		return m.Status == database.StatusSent
	})
	if len(line.sent) != 1 || line.sent[0] != "+15185550001: hi back" {
		t.Fatalf("line got %q", line.sent)
	}

	var thread struct{ Messages []database.Message }
	call(t, srv, "GET", "/v1/threads/+15185550001", tok, nil, &thread)
	if len(thread.Messages) != 2 || thread.Messages[0].Body != "hey" || thread.Messages[1].Body != "hi back" {
		t.Fatalf("thread: %+v", thread.Messages)
	}

	call(t, srv, "POST", "/v1/threads/15185550001/read", tok, nil, nil)
	call(t, srv, "GET", "/v1/threads", tok, nil, &threads)
	for _, th := range threads.Threads {
		if th.Peer == "+15185550001" && th.Unread != 0 {
			t.Fatalf("still unread: %+v", th)
		}
	}

	if code := call(t, srv, "POST", "/v1/threads/911", tok, map[string]string{"body": "x"}, nil); code != 400 {
		t.Fatalf("bad number: %d", code)
	}
	if code := call(t, srv, "POST", "/v1/threads/5185550001", tok, map[string]string{"body": "   "}, nil); code != 400 {
		t.Fatalf("empty: %d", code)
	}
}

func TestSendFailure(t *testing.T) {
	a, srv, line := setup(t)
	line.fail = errors.New("not registered with VoIP.ms yet")
	tok := login(t, srv)
	var sent struct{ Message database.Message }
	call(t, srv, "POST", "/v1/threads/5185550001", tok, map[string]string{"body": "hi"}, &sent)
	waitFor(t, func() bool {
		var m database.Message
		a.db.First(&m, "id = ?", sent.Message.ID)
		return m.Status == database.StatusFailed && m.Error == "not registered with VoIP.ms yet"
	})
}

func TestCalls(t *testing.T) {
	a, srv, _ := setup(t)
	tok := login(t, srv)
	// No app connected: turned away at once, logged as missed.
	if a.CallRinging(a.lines[0], &voip.Call{ID: "c1", Direction: "in", Peer: "+15185550001"}) {
		t.Fatal("rang with no app open")
	}
	var out struct{ Calls []database.Call }
	call(t, srv, "GET", "/v1/calls", tok, nil, &out)
	if len(out.Calls) != 1 || out.Calls[0].Status != database.CallMissed {
		t.Fatalf("calls: %+v", out.Calls)
	}
}

func TestCallQuality(t *testing.T) {
	a, srv, _ := setup(t)
	tok := login(t, srv)
	a.CallRinging(a.lines[0], &voip.Call{ID: "c1", Direction: "in", Peer: "+15185550001"})
	q := map[string]any{"rttMs": 40, "bufferMs": 60, "jitterMs": 5, "received": 100, "lost": 1, "concealedPct": 0.5}
	if code := call(t, srv, "POST", "/v1/calls/c1/quality", tok, q, nil); code != 200 {
		t.Fatalf("quality: %d", code)
	}
	if code := call(t, srv, "POST", "/v1/calls/nope/quality", tok, q, nil); code != 404 {
		t.Fatalf("unknown call: %d", code)
	}
	sdp := map[string]string{"sdp": "v=0"}
	if code := call(t, srv, "POST", "/v1/calls/c1/reconnect", tok, sdp, nil); code != 404 {
		t.Fatalf("reconnecting a call that's over: %d", code)
	}
	if code := call(t, srv, "POST", "/v1/calls/c1/reconnect", "", sdp, nil); code != 401 {
		t.Fatalf("reconnect, signed out: %d", code)
	}
	if code := call(t, srv, "POST", "/v1/calls/c1/quality", "", q, nil); code != 401 {
		t.Fatalf("signed out: %d", code)
	}
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	for i := 0; i < 100; i++ {
		if ok() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("timed out")
}

func TestDeleteMessage(t *testing.T) {
	a, srv, _ := setup(t)
	tok := login(t, srv)
	a.TextReceived(line1, "+15185550001", "theirs", "call-1")
	var sent struct{ Message database.Message }
	call(t, srv, "POST", "/v1/threads/5185550001", tok, map[string]string{"body": "ours"}, &sent)
	waitFor(t, func() bool {
		var m database.Message
		a.db.First(&m, "id = ?", sent.Message.ID)
		return m.Status == database.StatusSent
	})
	var in database.Message
	a.db.First(&in, "direction = ?", database.In)
	md, err := a.storeMedia(in.ID, 0, "image/png", []byte("x"))
	if err != nil {
		t.Fatal(err)
	}

	if code := call(t, srv, "DELETE", "/v1/messages/"+in.ID, "", nil, nil); code != 401 {
		t.Fatalf("signed out: %d", code)
	}
	if code := call(t, srv, "DELETE", "/v1/messages/"+in.ID, tok, nil, nil); code != 200 {
		t.Fatalf("delete received: %d", code)
	}
	if _, err := os.Stat(filepath.Join(a.mediaDir(), md.ID)); !os.IsNotExist(err) {
		t.Fatalf("attachment left behind: %v", err)
	}
	var thread struct{ Messages []database.Message }
	call(t, srv, "GET", "/v1/threads/5185550001", tok, nil, &thread)
	if len(thread.Messages) != 1 || thread.Messages[0].ID != sent.Message.ID {
		t.Fatalf("after one: %+v", thread.Messages)
	}
	// Twice is fine: two apps may delete the same text.
	for range 2 {
		if code := call(t, srv, "DELETE", "/v1/messages/"+sent.Message.ID, tok, nil, nil); code != 200 {
			t.Fatalf("delete sent: %d", code)
		}
	}
	var threads struct{ Threads []threadSummary }
	call(t, srv, "GET", "/v1/threads", tok, nil, &threads)
	if len(threads.Threads) != 0 {
		t.Fatalf("empty conversation still listed: %+v", threads.Threads)
	}
}
