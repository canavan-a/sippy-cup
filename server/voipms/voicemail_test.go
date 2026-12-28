package voipms

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestVoicemail(t *testing.T) {
	var got []map[string]string
	answers := map[string]string{
		"getDIDsInfo": `{"status":"success","dids":[
			{"did":"5185953475","routing":"account:1_a","failover_busy":"vm:5185953475","failover_unreachable":"vm:5185953475","failover_noanswer":"sys:hangup"},
			{"did":5185550142,"routing":"vm:77"}]}`,
		"getVoicemailMessages": `{"status":"success","messages":[
			{"mailbox":5185953475,"folder":"INBOX","message_num":"10","date":"2026-07-01 09:00:00","callerid":"5185550001","duration":"00:01:05","urgent":"no","listened":"yes"},
			{"mailbox":5185953475,"folder":"INBOX","message_num":2,"date":"2026-12-24 12:30:00","callerid":"\"JO SMITH\" <5185550002>","duration":"00:00:09","urgent":"no","listened":"no"}]}`,
		"getVoicemailMessageFile": `{"status":"success","message":{"mailbox":"5185953475","folder":"INBOX","message_num":"2","data":"` + base64.StdEncoding.EncodeToString([]byte("mp3")) + `"}}`,
		"delMessages":             `{"status":"success"}`,
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseMultipartForm(1 << 20)
		p := map[string]string{}
		for k, v := range r.MultipartForm.Value {
			p[k] = v[0]
		}
		got = append(got, p)
		_, _ = w.Write([]byte(answers[p["method"]]))
	}))
	defer srv.Close()
	c := New("me@example.com", "pw")
	c.Endpoint = srv.URL
	ctx := context.Background()

	boxes, err := c.VoicemailBoxes(ctx)
	if err != nil || len(boxes) != 2 || len(boxes["5185953475"]) != 1 || boxes["5185953475"][0] != "+15185953475" || boxes["77"][0] != "+15185550142" {
		t.Fatalf("boxes %v %v", boxes, err)
	}

	list, err := c.VoicemailMessages(ctx, "5185953475", time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC), time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC))
	if err != nil || len(list) != 2 || list[0].Num != "2" || list[1].Num != "10" || !list[1].Listened || list[0].Listened {
		t.Fatalf("list %+v %v", list, err)
	}
	if p := got[len(got)-1]; p["date_from"] != "2026-01-01" || p["date_to"] != "2026-12-27" {
		t.Fatalf("asked %v", p)
	}
	if n, name := list[0].Caller(); n != "+15185550002" || name != "JO SMITH" {
		t.Fatalf("caller %q %q", n, name)
	}
	if n, name := (VoicemailMessage{CallerID: "Unknown"}).Caller(); n != "anonymous" || name != "" {
		t.Fatalf("no number: %q %q", n, name)
	}
	if s := list[1].Seconds(); s != 65 {
		t.Fatalf("seconds %d", s)
	}
	// Eastern: UTC-5 in December, UTC-4 in July.
	if at, ok := list[0].Time(); !ok || !at.Equal(time.Date(2026, 12, 24, 17, 30, 0, 0, time.UTC)) {
		t.Fatalf("winter %v", at)
	}
	if at, _ := list[1].Time(); !at.Equal(time.Date(2026, 7, 1, 13, 0, 0, 0, time.UTC)) {
		t.Fatalf("summer %v", at)
	}

	if data, err := c.VoicemailFile(ctx, list[0]); err != nil || string(data) != "mp3" {
		t.Fatalf("file %q %v", data, err)
	}
	answers["getVoicemailMessageFile"] = `{"status":"success","message":{"data":false}}`
	if _, err := c.VoicemailFile(ctx, list[0]); !errors.Is(err, ErrNoAudio) {
		t.Fatalf("no audio: %v", err)
	}

	// Never the call that empties the whole box.
	n := len(got)
	if err := c.DeleteVoicemail(ctx, VoicemailMessage{Mailbox: "5185953475", Folder: "INBOX"}); err == nil || len(got) != n {
		t.Fatalf("delete without a number was sent: %v", err)
	}
	if err := c.DeleteVoicemail(ctx, list[0]); err != nil {
		t.Fatal(err)
	}
	if p := got[len(got)-1]; p["method"] != "delMessages" || p["folder"] != "INBOX" || p["message_num"] != "2" {
		t.Fatalf("delete sent %v", p)
	}
	answers["getVoicemailMessages"] = `{"status":"no_messages"}`
	if list, err := c.VoicemailMessages(ctx, "77", time.Now(), time.Now()); err != nil || len(list) != 0 {
		t.Fatalf("empty box: %v %v", list, err)
	}
}

// The WAV is asked for again when it comes back empty, then the MP3.
func TestVoicemailFileFormats(t *testing.T) {
	for _, wavOn := range []int{1, 3, 0} { // the try that has the WAV; 0: never
		var asked []string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			f := r.FormValue("format")
			asked = append(asked, f)
			data := ""
			if f == "mp3" || len(asked) == wavOn {
				data = base64.StdEncoding.EncodeToString([]byte(f))
			}
			_, _ = w.Write([]byte(`{"status":"success","message":{"data":"` + data + `"}}`))
		}))
		c := New("u", "p")
		c.Endpoint = srv.URL
		data, err := c.VoicemailFile(context.Background(), VoicemailMessage{Mailbox: "1", Folder: "INBOX", Num: "0"})
		srv.Close()
		want, tries := "wav", wavOn
		if wavOn == 0 {
			want, tries = "mp3", 4
		}
		if err != nil || string(data) != want || len(asked) != tries {
			t.Errorf("WAV on try %d: got %q %v after %v", wavOn, data, err, asked)
		}
	}
}
