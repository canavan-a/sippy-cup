package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"main/database"
	"main/voipms"
)

// fakeBox is a voicemail box that behaves like VoIP.ms's: messages are
// renumbered after a delete.
type fakeBox struct {
	msgs    []voipms.VoicemailMessage
	noAudio int  // file requests to answer without audio
	refuse  bool // deletes fail
	deleted []string
}

func (f *fakeBox) VoicemailBoxes(context.Context) (map[string][]string, error) {
	return map[string][]string{"100": {line1}, "999": {"+15185559999"}}, nil
}

func (f *fakeBox) VoicemailMessages(_ context.Context, box string, _, _ time.Time) ([]voipms.VoicemailMessage, error) {
	if box != "100" {
		return nil, errors.New("asked for a box that isn't ours")
	}
	var out []voipms.VoicemailMessage
	for i, m := range f.msgs {
		m.Num = fmt.Sprint(i)
		out = append(out, m)
	}
	return out, nil
}

func (f *fakeBox) VoicemailFile(_ context.Context, m voipms.VoicemailMessage) ([]byte, error) {
	if f.noAudio > 0 {
		f.noAudio--
		return nil, voipms.ErrNoAudio
	}
	return []byte("audio of " + m.CallerID), nil
}

func (f *fakeBox) DeleteVoicemail(_ context.Context, m voipms.VoicemailMessage) error {
	if f.refuse {
		return errors.New("VoIP.ms API: error_deleting_msg")
	}
	var i int
	_, _ = fmt.Sscan(m.Num, &i)
	f.deleted = append(f.deleted, f.msgs[i].CallerID)
	f.msgs = append(f.msgs[:i:i], f.msgs[i+1:]...)
	return nil
}

func TestVoicemail(t *testing.T) {
	a, srv, _ := setup(t)
	tok := login(t, srv)
	now := time.Now().UTC()
	a.now = func() time.Time { return now }
	msg := func(caller, date string) voipms.VoicemailMessage {
		return voipms.VoicemailMessage{Mailbox: "100", Folder: "INBOX", Date: date, CallerID: caller, Duration: "00:00:07"}
	}
	box := &fakeBox{msgs: []voipms.VoicemailMessage{
		msg("5185550001", "2026-12-01 10:00:00"), msg("5185550002", "2026-12-02 10:00:00"), msg("5185550003", "2026-12-03 10:00:00"),
	}}
	a.Voicemail = box
	s := &voicemailSync{tries: map[string]int{}, next: map[string]time.Time{}}
	sync := func() {
		t.Helper()
		if err := a.syncVoicemail(context.Background(), s); err != nil {
			t.Fatal(err)
		}
	}
	type answer struct {
		On         bool
		Voicemails []database.Voicemail
	}
	list := func() []database.Voicemail {
		t.Helper()
		var out answer
		if code := call(t, srv, "GET", "/v1/voicemails", tok, nil, &out); code != 200 || !out.On {
			t.Fatalf("list: %d on=%v", code, out.On)
		}
		return out.Voicemails
	}
	audio := func(id, token string) (int, string) {
		res, err := http.Get(srv.URL + "/v1/voicemails/" + id + "/audio?token=" + token)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(b)
	}

	// The first recording doesn't come at first (both asks); it's retried.
	box.noAudio = 2
	sync()
	vs := list()
	if len(vs) != 3 || vs[0].Peer != "+15185550003" || vs[0].Line != line1 || vs[0].Seconds != 7 || !vs[0].HasAudio || vs[2].HasAudio {
		t.Fatalf("after the first look: %+v", vs)
	}
	sync()
	sync() // looking again adds nothing
	if vs = list(); len(vs) != 3 || !vs[2].HasAudio {
		t.Fatalf("after more: %+v", vs)
	}
	if code, body := audio(vs[1].ID, tok); code != 200 || body != "audio of 5185550002" {
		t.Fatalf("audio: %d %q", code, body)
	}
	if code, _ := audio(vs[1].ID, "nope"); code != 401 {
		t.Fatalf("audio signed out: %d", code)
	}

	// Read, and unread again.
	id := vs[2].ID
	call(t, srv, "POST", "/v1/voicemails/"+id+"/read", tok, map[string]bool{"read": true}, nil)
	if vs = list(); vs[2].ReadAt == nil || vs[1].ReadAt != nil {
		t.Fatalf("read: %+v", vs)
	}
	call(t, srv, "POST", "/v1/voicemails/"+id+"/read", tok, map[string]bool{"read": false}, nil)
	if vs = list(); vs[2].ReadAt != nil {
		t.Fatalf("unread: %+v", vs[2])
	}

	// Delete the first two: gone here at once, then one by one over there,
	// after its renumbering has settled, and never the third.
	for _, v := range vs[1:] {
		if code := call(t, srv, "DELETE", "/v1/voicemails/"+v.ID, tok, nil, nil); code != 200 {
			t.Fatalf("delete: %d", code)
		}
	}
	if left := list(); len(left) != 1 || left[0].Peer != "+15185550003" {
		t.Fatalf("after delete: %+v", left)
	}
	if code, _ := audio(id, tok); code != 404 {
		t.Fatalf("deleted audio: %d", code)
	}
	sync()
	sync() // too soon for the second
	if len(box.deleted) != 1 {
		t.Fatalf("deleted at once: %v", box.deleted)
	}
	now = now.Add(voicemailEvery)
	sync()
	now = now.Add(voicemailEvery)
	sync()
	if len(box.deleted) != 2 || len(box.msgs) != 1 || box.msgs[0].CallerID != "5185550003" {
		t.Fatalf("deleted %v, left %+v", box.deleted, box.msgs)
	}

	// VoIP.ms won't delete it: it stays gone here, and new ones still arrive.
	box.refuse = true
	call(t, srv, "DELETE", "/v1/voicemails/"+list()[0].ID, tok, nil, nil)
	if err := a.syncVoicemail(context.Background(), s); err == nil {
		t.Fatal("refused delete not reported")
	}
	box.msgs = append(box.msgs, msg(`"JO" <5185550004>`, "2026-12-04 10:00:00"))
	for range 5 {
		now = now.Add(voicemailEvery)
		_ = a.syncVoicemail(context.Background(), s)
	}
	if vs = list(); len(vs) != 1 || vs[0].Name != "JO" || !vs[0].HasAudio {
		t.Fatalf("after a refused delete: %+v", vs)
	}
}

func TestVoicemailType(t *testing.T) {
	for body, want := range map[string]string{"RIFF....WAVE": "audio/wav", "\xff\xe3\x38\xc4": "audio/mpeg", "": "audio/mpeg"} {
		p := filepath.Join(t.TempDir(), "x")
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := voicemailType(p); got != want {
			t.Errorf("%q: %s, want %s", body, got, want)
		}
	}
}
