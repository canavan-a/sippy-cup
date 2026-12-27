package voip

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/emiago/sipgo"
	"github.com/emiago/sipgo/sip"
)

const (
	theirSDP = "v=0\r\nc=IN IP4 127.0.0.1\r\nm=audio 4000 RTP/AVP 0\r\n"
	ourSDP   = "v=0\r\nc=IN IP4 127.0.0.1\r\nm=audio 5000 RTP/AVP 0 101\r\n"
)

// ring has the fake VoIP.ms call our registered contact.
func (f *fakeVoIPms) ring(ctx context.Context, from string) (*sipgo.DialogClientSession, error) {
	f.mu.Lock()
	contact := *f.contact
	f.mu.Unlock()
	me := sip.Uri{Scheme: "sip", Host: "127.0.0.1", Port: f.port}
	ua := &sipgo.DialogUA{Client: f.client, ContactHDR: sip.ContactHeader{Address: me}}
	fromH := &sip.FromHeader{Address: sip.Uri{Scheme: "sip", User: from, Host: "127.0.0.1"}}
	fromH.Params.Add("tag", sip.GenerateTagN(8))
	return ua.Invite(ctx, contact, []byte(theirSDP), fromH, sip.NewHeader("Content-Type", "application/sdp"))
}

func ringing(calls chan *Call) func(*Line) {
	return func(l *Line) { l.OnCall = func(c *Call) bool { calls <- c; return true } }
}

func waitCall(t *testing.T, calls chan *Call) *Call {
	t.Helper()
	select {
	case c := <-calls:
		return c
	case <-time.After(5 * time.Second):
		t.Fatal("never rang")
	}
	return nil
}

func waitDone(t *testing.T, c *Call, reason string) {
	t.Helper()
	select {
	case <-c.Done():
		if c.Reason() != reason {
			t.Fatalf("ended with %q, want %q", c.Reason(), reason)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("call never ended")
	}
}

func TestInboundCall(t *testing.T) {
	f := newFake(t)
	calls := make(chan *Call, 1)
	// The line sends 180 as soon as OnCall returns: hold it until we're
	// listening for responses, or the 180 can come and go before that.
	listening := make(chan struct{})
	_, states := startLine(t, f, testPass, func(l *Line) {
		l.OnCall = func(c *Call) bool { calls <- c; <-listening; return true }
	})
	waitState(t, states, "registered")

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	dlg, err := f.ring(ctx, "15185550003")
	if err != nil {
		t.Fatal(err)
	}
	c := waitCall(t, calls)
	if c.Peer != "+15185550003" || string(c.RemoteSDP) != theirSDP {
		t.Fatalf("call from %q sdp %q", c.Peer, c.RemoteSDP)
	}
	answered := make(chan error, 1)
	var sawRinging bool
	waited := make(chan error, 1)
	go func() {
		waited <- dlg.WaitAnswer(ctx, sipgo.AnswerOptions{OnResponse: func(r *sip.Response) error {
			sawRinging = sawRinging || r.StatusCode == 180
			return nil
		}})
	}()
	time.Sleep(50 * time.Millisecond)
	close(listening)
	// And answer a moment later: sipgo's client can drop a 180 that the
	// 200 follows right behind.
	go func() { time.Sleep(100 * time.Millisecond); answered <- c.Answer([]byte(ourSDP)) }()
	if err := <-waited; err != nil {
		t.Fatal(err)
	}
	if !sawRinging || string(dlg.InviteResponse.Body()) != ourSDP {
		t.Fatalf("ringing %v, answer %q", sawRinging, dlg.InviteResponse.Body())
	}
	if err := dlg.Ack(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-answered; err != nil {
		t.Fatal(err)
	}
	// They hang up.
	if err := dlg.Bye(ctx); err != nil {
		t.Fatal(err)
	}
	waitDone(t, c, "they hung up")
}

func TestInboundDeclinedAndCancelled(t *testing.T) {
	f := newFake(t)
	calls := make(chan *Call, 1)
	_, states := startLine(t, f, testPass, ringing(calls))
	waitState(t, states, "registered")

	// Declined in the app: 486.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	dlg, err := f.ring(ctx, "15185550004")
	if err != nil {
		t.Fatal(err)
	}
	c := waitCall(t, calls)
	go c.Hangup()
	err = dlg.WaitAnswer(ctx, sipgo.AnswerOptions{})
	var bad *sipgo.ErrDialogResponse
	if !errors.As(err, &bad) || bad.Res.StatusCode != 486 {
		t.Fatalf("want 486, got %v", err)
	}
	waitDone(t, c, "declined")

	// The caller gives up while it rings: CANCEL.
	ring, stop := context.WithCancel(context.Background())
	dlg, err = f.ring(ring, "15185550005")
	if err != nil {
		t.Fatal(err)
	}
	c = waitCall(t, calls)
	go func() { time.Sleep(100 * time.Millisecond); stop() }()
	_ = dlg.WaitAnswer(ring, sipgo.AnswerOptions{})
	waitDone(t, c, "caller hung up")
}

func TestOutboundCall(t *testing.T) {
	invites := make(chan *sip.Request, 2)
	byes := make(chan struct{}, 1)
	f := newFake(t, func(f *fakeVoIPms) {
		f.srv.OnInvite(func(req *sip.Request, tx sip.ServerTransaction) {
			if !f.authorizedAs(req, tx, "Proxy") {
				return
			}
			invites <- req
			_ = tx.Respond(sip.NewResponseFromRequest(req, 180, "Ringing", nil))
			time.Sleep(50 * time.Millisecond) // sipgo handles each datagram on its own goroutine
			res := sip.NewSDPResponseFromRequest(req, []byte(theirSDP))
			res.AppendHeader(&sip.ContactHeader{Address: sip.Uri{Scheme: "sip", Host: "127.0.0.1", Port: f.port}})
			_ = tx.Respond(res)
		})
		f.srv.OnAck(func(*sip.Request, sip.ServerTransaction) {})
		f.srv.OnBye(func(req *sip.Request, tx sip.ServerTransaction) {
			_ = tx.Respond(sip.NewResponseFromRequest(req, 200, "OK", nil))
			byes <- struct{}{}
		})
	})
	l, states := startLine(t, f, testPass)
	waitState(t, states, "registered")

	rang, answered := make(chan struct{}, 1), make(chan []byte, 1)
	c, err := l.Dial("+15185550006", []byte(ourSDP), func(c *Call) {
		c.OnRinging = func() { rang <- struct{}{} }
		c.OnAnswered = func(sdp []byte) { answered <- sdp }
	})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case sdp := <-answered:
		if string(sdp) != theirSDP {
			t.Fatalf("their SDP %q", sdp)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("never answered")
	}
	req := <-invites
	if req.Recipient.User != "15185550006" || string(req.Body()) != ourSDP {
		t.Fatalf("INVITE to %q with %q", req.Recipient.User, req.Body())
	}
	select {
	case <-rang:
	default:
		t.Fatal("no ringing")
	}
	c.Hangup()
	select {
	case <-byes:
	case <-time.After(5 * time.Second):
		t.Fatal("no BYE")
	}
	waitDone(t, c, "hung up")
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.badAuths != 0 {
		t.Fatalf("%d bad digests", f.badAuths)
	}
}

// 911 goes out as is, not as an 11-digit number.
func TestDialEmergency(t *testing.T) {
	invites := make(chan string, 2)
	f := newFake(t, func(f *fakeVoIPms) {
		f.srv.OnInvite(func(req *sip.Request, tx sip.ServerTransaction) {
			if !f.authorizedAs(req, tx, "Proxy") {
				return
			}
			invites <- req.Recipient.User
			_ = tx.Respond(sip.NewResponseFromRequest(req, 486, "Busy Here", nil))
		})
	})
	l, states := startLine(t, f, testPass)
	waitState(t, states, "registered")
	c, err := l.Dial("911", []byte(ourSDP), nil)
	if err != nil {
		t.Fatal(err)
	}
	waitDone(t, c, "busy")
	if got := <-invites; got != "911" {
		t.Fatalf("INVITE to %q", got)
	}
}

func TestDialFailure(t *testing.T) {
	f := newFake(t, func(f *fakeVoIPms) {
		f.srv.OnInvite(func(req *sip.Request, tx sip.ServerTransaction) {
			if !f.authorizedAs(req, tx, "Proxy") {
				return
			}
			_ = tx.Respond(sip.NewResponseFromRequest(req, 486, "Busy Here", nil))
		})
	})
	l, states := startLine(t, f, testPass)
	waitState(t, states, "registered")
	c, err := l.Dial("+15185550007", []byte(ourSDP), nil)
	if err != nil {
		t.Fatal(err)
	}
	waitDone(t, c, "busy")
}
