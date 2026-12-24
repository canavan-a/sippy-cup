package api

import (
	"net/url"
	"testing"
	"time"

	"main/database"
	"main/voip"
)

// Two numbers: a conversation with the same person on each is two threads,
// a text goes out on the line it's sent from, and the webhook files a text
// under the number it was sent to.
func TestLines(t *testing.T) {
	a, srv, first := setup(t)
	second := a.lines[1].SIP.(*fakeLine)
	tok := login(t, srv)

	var status struct {
		Lines []lineInfo
	}
	call(t, srv, "GET", "/v1/status", tok, nil, &status)
	if len(status.Lines) != 2 || status.Lines[0].ID != line1 || status.Lines[1].Name != "Work" || status.Lines[1].Status != "registered" {
		t.Fatalf("status: %+v", status.Lines)
	}

	a.TextReceived(line1, "+15185550001", "to personal", "c1")
	a.now = func() time.Time { return time.Now().UTC().Add(time.Second) }
	a.TextReceived(line2, "+15185550001", "to work", "c2")

	var threads struct{ Threads []threadSummary }
	call(t, srv, "GET", "/v1/threads", tok, nil, &threads)
	if len(threads.Threads) != 2 || threads.Threads[0].Line != line2 || threads.Threads[1].Line != line1 {
		t.Fatalf("all threads: %+v", threads.Threads)
	}
	call(t, srv, "GET", "/v1/threads?line=5185550142", tok, nil, &threads)
	if len(threads.Threads) != 1 || threads.Threads[0].Body != "to work" {
		t.Fatalf("work threads: %+v", threads.Threads)
	}
	if code := call(t, srv, "GET", "/v1/threads?line=5185550000", tok, nil, nil); code != 400 {
		t.Fatalf("not our number: %d", code)
	}

	// Reading one line's thread leaves the other unread.
	call(t, srv, "POST", "/v1/threads/5185550001/read?line="+url.QueryEscape(line2), tok, nil, nil)
	call(t, srv, "GET", "/v1/threads", tok, nil, &threads)
	for _, th := range threads.Threads {
		if want := map[string]int{line1: 1, line2: 0}[th.Line]; th.Unread != want {
			t.Fatalf("unread on %s: %d, want %d", th.Line, th.Unread, want)
		}
	}

	// Sending from Work goes over Work's SIP line only.
	var sent struct{ Message database.Message }
	if code := call(t, srv, "POST", "/v1/threads/5185550001?line="+url.QueryEscape(line2), tok, map[string]string{"body": "from work"}, &sent); code != 200 {
		t.Fatalf("send: %d", code)
	}
	if sent.Message.Line != line2 {
		t.Fatalf("sent on %q", sent.Message.Line)
	}
	waitFor(t, func() bool {
		second.mu.Lock()
		defer second.mu.Unlock()
		return len(second.sent) == 1
	})
	if len(first.sent) != 0 {
		t.Fatalf("personal sent %q", first.sent)
	}
	var th struct{ Messages []database.Message }
	call(t, srv, "GET", "/v1/threads/5185550001?line="+url.QueryEscape(line2), tok, nil, &th)
	if len(th.Messages) != 2 || th.Messages[0].Body != "to work" || th.Messages[1].Body != "from work" {
		t.Fatalf("work thread: %+v", th.Messages)
	}

	// The webhook files by the number it was sent to.
	q := url.Values{"to": {"5185550142"}, "from": {"5185550009"}, "message": {"webhook to work"}, "id": {"901"}}
	if code := hook(t, srv.URL, testHookSecret, q); code != 202 {
		t.Fatalf("hook: %d", code)
	}
	m, _ := database.First[database.Message](a.db.Where("voipms_id = ?", "901"))
	if m == nil || m.Line != line2 {
		t.Fatalf("webhook text: %+v", m)
	}

	// A call to Work is logged on Work.
	a.CallRinging(a.lines[1], &voip.Call{ID: "w1", Direction: "in", Peer: "+15185550001"})
	var calls struct{ Calls []database.Call }
	call(t, srv, "GET", "/v1/calls?line="+url.QueryEscape(line2), tok, nil, &calls)
	if len(calls.Calls) != 1 || calls.Calls[0].Line != line2 {
		t.Fatalf("work calls: %+v", calls.Calls)
	}
	call(t, srv, "GET", "/v1/calls?line="+url.QueryEscape(line1), tok, nil, &calls)
	if len(calls.Calls) != 0 {
		t.Fatalf("personal calls: %+v", calls.Calls)
	}

	// Dialing from a number we don't have is refused.
	if code := call(t, srv, "POST", "/v1/calls", tok, map[string]string{"to": "5185550001", "sdp": "x", "line": "5185550000"}, nil); code != 400 {
		t.Fatalf("dial from a stranger's number: %d", code)
	}
}

// Rows from before lines existed belong to the first line.
func TestAdoptOldRows(t *testing.T) {
	a, _, _ := setup(t)
	a.db.Omit("Media").Create(&database.Message{ID: "old", Direction: database.In, Peer: "+15185550001", Body: "x", Status: database.StatusReceived, CreatedAt: a.now()})
	a.db.Create(&database.Call{ID: "oldc", Direction: database.In, Peer: "+15185550001", Status: database.CallMissed, StartedAt: a.now()})
	a.AdoptOldRows()
	m, _ := database.First[database.Message](a.db.Where("id = ?", "old"))
	c, _ := database.First[database.Call](a.db.Where("id = ?", "oldc"))
	if m.Line != line1 || c.Line != line1 {
		t.Fatalf("message on %q, call on %q", m.Line, c.Line)
	}
}
