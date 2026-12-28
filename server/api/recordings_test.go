package api

import (
	"io"
	"log/slog"
	"net/http"
	"os"
	"testing"
	"time"

	"main/database"
	"main/media"
)

func TestRecordings(t *testing.T) {
	a, srv, _ := setup(t)
	tok := login(t, srv)
	e, err := media.NewEngine(media.Config{RTPMin: 22000, RTPMax: 22010}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	b, err := e.NewBridge()
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	lc := &liveCall{bridge: b, line: a.lines[0], rec: database.Call{ID: "c1", Line: line1, Direction: database.Out, Peer: "+15185550001", Status: database.CallDialing, StartedAt: a.now()}}
	a.addLive(lc)

	on, off := map[string]bool{"on": true}, map[string]bool{"on": false}
	var out struct{ Call database.Call }
	if code := call(t, srv, "POST", "/v1/calls/c1/record", "", on, nil); code != 401 {
		t.Fatalf("signed out: %d", code)
	}
	if code := call(t, srv, "POST", "/v1/calls/c1/record", tok, on, nil); code != 409 {
		t.Fatalf("before the answer: %d", code)
	}
	a.markActive(lc)
	for range 2 { // asking twice is one recording
		if code := call(t, srv, "POST", "/v1/calls/c1/record", tok, on, &out); code != 200 || !out.Call.Recording {
			t.Fatalf("record: %d %+v", code, out.Call)
		}
	}
	var list struct{ Recordings []database.Recording }
	get := func() []database.Recording {
		list.Recordings = nil
		if code := call(t, srv, "GET", "/v1/recordings", tok, nil, &list); code != 200 {
			t.Fatalf("list: %d", code)
		}
		return list.Recordings
	}
	if n := len(get()); n != 0 {
		t.Fatalf("%d listed while recording", n)
	}
	time.Sleep(600 * time.Millisecond)
	out.Call = database.Call{}
	if code := call(t, srv, "POST", "/v1/calls/c1/record", tok, off, &out); code != 200 || out.Call.Recording {
		t.Fatalf("stop: %d %+v", code, out.Call)
	}
	// A second one, ended by the call ending; then no more.
	call(t, srv, "POST", "/v1/calls/c1/record", tok, on, nil)
	a.endRecording(lc)
	if code := call(t, srv, "POST", "/v1/calls/c1/record", tok, on, nil); code != 404 {
		t.Fatalf("after the end: %d", code)
	}
	recs := get()
	if len(recs) != 2 || recs[1].Seconds != 1 || recs[1].Peer != "+15185550001" || recs[1].CallID != "c1" {
		t.Fatalf("recordings: %+v", recs)
	}

	audio := srv.URL + "/v1/recordings/" + recs[1].ID + "/audio"
	fetch := func(q string) (int, string) {
		res, err := http.Get(audio + q)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		body, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(body[:min(4, len(body))])
	}
	if code, _ := fetch(""); code != 401 {
		t.Fatalf("audio, signed out: %d", code)
	}
	if code, head := fetch("?token=" + tok); code != 200 || head != "RIFF" {
		t.Fatalf("audio: %d %q", code, head)
	}

	id := recs[1].ID
	if code := call(t, srv, "DELETE", "/v1/recordings/"+id, tok, nil, nil); code != 200 {
		t.Fatalf("delete: %d", code)
	}
	if _, err := os.Stat(a.recordingPath(id)); !os.IsNotExist(err) {
		t.Fatal("the audio is still there")
	}
	if code, _ := fetch("?token=" + tok); code != 404 {
		t.Fatalf("deleted audio: %d", code)
	}

	// One the server was stopped in the middle of, and one with no file.
	left := get()[0]
	a.db.Model(&left).Update("done", false)
	a.db.Create(&database.Recording{ID: "lost", CallID: "c0", StartedAt: a.now()})
	a.FinishRecordings()
	if recs := get(); len(recs) != 1 || recs[0].ID != left.ID {
		t.Fatalf("after a restart: %+v", recs)
	}
}
