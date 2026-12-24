package api

import (
	"context"
	"encoding/base64"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"

	"main/database"
)

const testHookSecret = "hook-secret-0123456789"

type fakeMMS struct {
	mu   sync.Mutex
	sent []string
}

func (f *fakeMMS) SendMMS(_ context.Context, from, to, message string, media [][]byte) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, from+">"+to+": "+message+" +"+string(rune('0'+len(media))))
	return "1", nil
}

func hook(t *testing.T, base, secret string, q url.Values) int {
	t.Helper()
	// VoIP.ms's own URL template separates parameters with ';'.
	res, err := http.Get(base + "/v1/hook/voipms/" + secret + "?" + strings.ReplaceAll(q.Encode(), "&", ";"))
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	return res.StatusCode
}

func TestWebhook(t *testing.T) {
	a, srv, _ := setup(t)
	tok := login(t, srv)
	q := url.Values{"to": {"5185953475"}, "from": {"5185550001"}, "message": {"hi by webhook"}, "id": {"777"}, "media": {""}}

	if code := hook(t, srv.URL, "wrong-secret-0123456789", q); code != 404 {
		t.Fatalf("wrong secret: %d", code)
	}
	if code := hook(t, srv.URL, testHookSecret, q); code != 202 {
		t.Fatalf("hook: %d", code)
	}
	// VoIP.ms retries until it hears 2xx: same ID, stored once.
	if code := hook(t, srv.URL, testHookSecret, q); code != 202 {
		t.Fatalf("retry: %d", code)
	}
	var th struct{ Messages []database.Message }
	call(t, srv, "GET", "/v1/threads/5185550001", tok, nil, &th)
	if len(th.Messages) != 1 || th.Messages[0].Body != "hi by webhook" {
		t.Fatalf("thread: %+v", th.Messages)
	}

	// The same text over SIP right after is the same text: dropped.
	a.TextReceived(line1, "+15185550001", "hi by webhook", "sip-1")
	// And one that came over SIP first isn't stored again by the webhook.
	a.TextReceived(line1, "+15185550001", "sip first", "sip-2")
	q.Set("id", "778")
	q.Set("message", "sip first")
	hook(t, srv.URL, testHookSecret, q)
	call(t, srv, "GET", "/v1/threads/5185550001", tok, nil, &th)
	if len(th.Messages) != 2 {
		t.Fatalf("want 2 after dedupe, got %d", len(th.Messages))
	}

	// Media only from voip.ms over https.
	if _, err := a.download("http://127.0.0.1/x.jpg", th.Messages[0].ID, 0); err == nil {
		t.Fatal("fetched a non-voip.ms URL")
	}
}

func TestSendPicture(t *testing.T) {
	a, srv, line := setup(t)
	tok := login(t, srv)
	png := []byte("\x89PNG\r\n\x1a\nfakepicture")
	body := map[string]any{"body": "look", "media": []map[string]string{{"type": "image/png", "data": base64.StdEncoding.EncodeToString(png)}}}

	// No REST API configured: refused up front.
	if code := call(t, srv, "POST", "/v1/threads/5185550001", tok, body, nil); code != 503 {
		t.Fatalf("without API: %d", code)
	}
	mms := &fakeMMS{}
	a.MMS = mms
	var sent struct{ Message database.Message }
	if code := call(t, srv, "POST", "/v1/threads/5185550001", tok, body, &sent); code != 200 {
		t.Fatalf("send: %d", code)
	}
	if len(sent.Message.Media) != 1 {
		t.Fatalf("media: %+v", sent.Message)
	}
	waitFor(t, func() bool {
		mms.mu.Lock()
		defer mms.mu.Unlock()
		return len(mms.sent) == 1 && mms.sent[0] == line1+">+15185550001: look +1"
	})
	if len(line.sent) != 0 {
		t.Fatal("a picture went over SIP")
	}

	// The picture is served to a signed-in app, by header or ?token=.
	id := sent.Message.Media[0].ID
	if res, _ := http.Get(srv.URL + "/v1/media/" + id); res.StatusCode != 401 {
		t.Fatalf("no token: %d", res.StatusCode)
	}
	res, err := http.Get(srv.URL + "/v1/media/" + id + "?token=" + tok)
	if err != nil || res.StatusCode != 200 || res.Header.Get("Content-Type") != "image/png" {
		t.Fatalf("media: %v %v", res, err)
	}
	got, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if string(got) != string(png) {
		t.Fatal("media bytes differ")
	}

	// It comes back with the thread.
	var th struct{ Messages []database.Message }
	call(t, srv, "GET", "/v1/threads/5185550001", tok, nil, &th)
	if len(th.Messages) != 1 || len(th.Messages[0].Media) != 1 {
		t.Fatalf("thread: %+v", th.Messages)
	}

	// Too many, or not a picture: refused.
	four := map[string]any{"media": []map[string]string{{"type": "image/png", "data": "AA=="}, {"type": "image/png", "data": "AA=="}, {"type": "image/png", "data": "AA=="}, {"type": "image/png", "data": "AA=="}}}
	if code := call(t, srv, "POST", "/v1/threads/5185550001", tok, four, nil); code != 400 {
		t.Fatalf("4 pictures: %d", code)
	}
	exe := map[string]any{"media": []map[string]string{{"type": "application/x-sh", "data": "AA=="}}}
	if code := call(t, srv, "POST", "/v1/threads/5185550001", tok, exe, nil); code != 400 {
		t.Fatalf("script: %d", code)
	}
}
