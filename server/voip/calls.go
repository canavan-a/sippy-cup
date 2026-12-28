package voip

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/emiago/sipgo"
	"github.com/emiago/sipgo/sip"

	"main/phone"
)

// RingTimeout is how long an inbound call rings the apps before it's turned
// away (VoIP.ms then goes to the DID's failover, e.g. voicemail).
const RingTimeout = 40 * time.Second

// Call is one call through VoIP.ms, either way. The SIP side only: audio is
// the media package's job, which hands us SDP and takes the remote's.
type Call struct {
	ID        string
	Direction string // in | out
	Peer      string // E.164, or "anonymous"

	// Inbound: VoIP.ms's offer. Outbound: its answer, once there is one.
	RemoteSDP []byte

	// Outbound progress, called from the dialing goroutine.
	OnRinging  func()           // 180 or 183: it's ringing, or as good as
	OnEarly    func(sdp []byte) // either, with audio: ringback or an announcement
	OnAnswered func(sdp []byte)

	l      *Line
	sipID  string
	srv    *sipgo.DialogServerSession
	cli    *sipgo.DialogClientSession
	answer chan answerReq
	cancel context.CancelFunc

	mu       sync.Mutex
	answered bool
	done     chan struct{}
	reason   string
}

type answerReq struct {
	sdp    []byte // nil: decline
	result chan error
}

// Done closes when the call is over; Reason says why.
func (c *Call) Done() <-chan struct{} { return c.done }

func (c *Call) Reason() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.reason
}

func (c *Call) Answered() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.answered
}

func (c *Call) end(reason string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	select {
	case <-c.done:
		return
	default:
	}
	c.reason = reason
	close(c.done)
}

// Answer picks up an inbound call with our SDP. It returns once VoIP.ms has
// acknowledged (or gave up on) the answer.
func (c *Call) Answer(sdp []byte) error {
	if c.Direction != "in" {
		return errors.New("not an inbound call")
	}
	r := answerReq{sdp: sdp, result: make(chan error, 1)}
	select {
	case c.answer <- r:
	case <-c.done:
		return errors.New("the call already ended")
	}
	return <-r.result
}

// Hangup ends the call however far along it is: declines a ringing inbound
// call, cancels an outbound one that hasn't been answered, or sends BYE.
func (c *Call) Hangup() {
	if c.Direction == "in" && !c.Answered() {
		r := answerReq{result: make(chan error, 1)}
		select {
		case c.answer <- r:
			<-r.result
		case <-c.done:
		}
		return
	}
	if c.Direction == "out" && !c.Answered() {
		c.cancel()
		return
	}
	// Ours, so record it before the BYE ends the dialog and the other side's
	// goroutine calls it theirs.
	c.end("hung up")
	ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
	defer cancel()
	var err error
	if c.srv != nil {
		err = c.srv.Bye(ctx)
	} else if c.cli != nil {
		err = c.cli.Bye(ctx)
	}
	if err != nil {
		c.l.log.Debug("sip bye", "error", err)
	}
	c.cancel()
}

// SecureMedia reports whether calls on the line use SRTP: VoIP.ms requires
// it with Encrypted SIP Traffic, which is what SIP over TLS is for.
func (l *Line) SecureMedia() bool { return l.cfg.TLS() }

// MediaIP is the address to put in our SDP: the public one VoIP.ms sees us
// at when we're behind NAT.
func (l *Line) MediaIP() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.contact.Host
}

func (l *Line) dialogUA() *sipgo.DialogUA {
	l.mu.Lock()
	contact := l.contact
	l.mu.Unlock()
	return &sipgo.DialogUA{Client: l.client, ContactHDR: sip.ContactHeader{Address: contact}}
}

func (l *Line) track(c *Call) {
	l.mu.Lock()
	if l.calls == nil {
		l.calls = map[string]*Call{}
	}
	l.calls[c.sipID] = c
	l.mu.Unlock()
	go func() {
		<-c.done
		l.mu.Lock()
		delete(l.calls, c.sipID)
		l.mu.Unlock()
	}()
}

func (l *Line) callFor(req *sip.Request) *Call {
	id := req.CallID()
	if id == nil {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.calls[id.Value()]
}

func (l *Line) onInvite(req *sip.Request, tx sip.ServerTransaction) {
	if !l.fromServer(req) {
		l.log.Warn("sip: ignored INVITE from a stranger", "source", req.Source())
		l.reply(req, tx, 403, "Forbidden")
		return
	}
	if l.callFor(req) != nil {
		// A re-INVITE (hold, session refresh): keep the media as it is.
		l.reply(req, tx, 488, "Not Acceptable Here")
		return
	}
	dlg, err := l.dialogUA().ReadInvite(req, tx)
	if err != nil {
		l.log.Warn("sip: bad INVITE", "error", err)
		l.reply(req, tx, 400, "Bad Request")
		return
	}
	defer dlg.Close()
	_, cancel := context.WithCancel(context.Background())
	defer cancel()
	c := &Call{
		ID: newCallID(), Direction: "in", Peer: callerOf(req), RemoteSDP: req.Body(),
		l: l, sipID: req.CallID().Value(), srv: dlg, cancel: cancel,
		answer: make(chan answerReq), done: make(chan struct{}),
	}
	l.track(c)
	_ = dlg.Respond(100, "Trying", nil)
	if l.OnCall == nil || !l.OnCall(c) {
		_ = dlg.Respond(480, "Temporarily Unavailable", nil)
		c.end("no app to ring")
		return
	}
	_ = dlg.Respond(180, "Ringing", nil)
	l.log.Info("sip: ringing", "from", c.Peer, "call", c.ID)

	timeout := time.NewTimer(RingTimeout)
	defer timeout.Stop()
	select {
	case <-dlg.Context().Done():
		c.end("caller hung up")
		return
	case <-timeout.C:
		_ = dlg.Respond(480, "Temporarily Unavailable", nil)
		c.end("no answer")
		return
	case r := <-c.answer:
		if r.sdp == nil {
			_ = dlg.Respond(486, "Busy Here", nil)
			c.end("declined")
			r.result <- nil
			return
		}
		c.mu.Lock()
		c.answered = true
		c.mu.Unlock()
		err := dlg.RespondSDP(r.sdp)
		if err != nil {
			c.end("answer failed: " + err.Error())
		}
		r.result <- err
		if err != nil {
			return
		}
	}
	select {
	case <-dlg.Context().Done():
		c.end("they hung up")
	case <-c.done:
	}
}

// Dial calls a NANP number (E.164) with our SDP offer. It returns at once;
// progress arrives on the Call's callbacks, and Done closes when it's over.
// Set the callbacks in setup, which runs before the INVITE goes out.
func (l *Line) Dial(to string, sdp []byte, setup func(*Call)) (*Call, error) {
	if !l.cfg.On() || l.client == nil {
		return nil, errors.New("SIP isn't set up on the server")
	}
	if l.State().Status != "registered" {
		return nil, errors.New("not registered with VoIP.ms yet")
	}
	ctx, cancel := context.WithCancel(context.Background())
	dest := l.serverURI(phone.Dial(to))
	req := sip.NewRequest(sip.INVITE, dest)
	req.AppendHeader(l.from())
	req.AppendHeader(&sip.ToHeader{Address: dest})
	req.AppendHeader(sip.NewHeader("Content-Type", "application/sdp"))
	req.AppendHeader(sip.NewHeader("User-Agent", "sippy-cup"))
	req.SetBody(sdp)
	req.SetDestination(l.dest())

	c := &Call{
		ID: newCallID(), Direction: "out", Peer: to,
		l: l, cancel: cancel, done: make(chan struct{}),
	}
	if setup != nil {
		setup(c)
	}
	dlg, err := l.dialogUA().WriteInvite(ctx, req)
	if err != nil {
		cancel()
		return nil, err
	}
	c.cli = dlg
	c.sipID = req.CallID().Value()
	l.track(c)

	go func() {
		defer cancel()
		defer dlg.Close()
		err := dlg.WaitAnswer(ctx, sipgo.AnswerOptions{
			Username: l.cfg.User, Password: l.cfg.Password,
			OnResponse: func(res *sip.Response) error {
				if res.StatusCode != 180 && res.StatusCode != 183 {
					return nil
				}
				l.log.Info("sip: ringing at the far end", "call", c.ID, "status", res.StatusCode, "audio", len(res.Body()) > 0)
				if c.OnRinging != nil {
					c.OnRinging()
				}
				if len(res.Body()) > 0 && c.OnEarly != nil {
					c.OnEarly(res.Body())
				}
				return nil
			},
		})
		if err != nil {
			var bad *sipgo.ErrDialogResponse
			switch {
			case ctx.Err() != nil:
				c.end("cancelled")
			case errors.As(err, &bad):
				c.end(dialFailure(bad.Res))
			default:
				c.end(err.Error())
			}
			return
		}
		c.mu.Lock()
		c.answered = true
		c.RemoteSDP = dlg.InviteResponse.Body()
		c.mu.Unlock()
		if err := dlg.Ack(ctx); err != nil {
			c.end("ack failed: " + err.Error())
			return
		}
		if c.OnAnswered != nil {
			c.OnAnswered(dlg.InviteResponse.Body())
		}
		select {
		case <-dlg.Context().Done():
			c.end("they hung up")
		case <-c.done:
		}
	}()
	return c, nil
}

// dialFailure says why VoIP.ms didn't connect an outbound call, in words.
func dialFailure(res *sip.Response) string {
	switch res.StatusCode {
	case 486, 600:
		return "busy"
	case 404, 484:
		return "number not in service"
	case 403:
		return "VoIP.ms refused the call (403): check the sub account's calling settings and balance"
	case 480, 408:
		return "no answer"
	case 487:
		return "cancelled"
	case 488:
		return "VoIP.ms didn't accept the audio format (488)"
	case 503:
		return "VoIP.ms couldn't route the call (503)"
	}
	return fmt.Sprintf("call failed: %d %s", res.StatusCode, res.Reason)
}

// onAck, onBye route in-dialog requests to their call.
func (l *Line) onAck(req *sip.Request, tx sip.ServerTransaction) {
	if c := l.callFor(req); c != nil && c.srv != nil {
		_ = c.srv.ReadAck(req, tx)
	}
}

func (l *Line) onBye(req *sip.Request, tx sip.ServerTransaction) {
	c := l.callFor(req)
	if c == nil || !l.fromServer(req) {
		l.reply(req, tx, 481, "Call Does Not Exist")
		return
	}
	var err error
	if c.srv != nil {
		err = c.srv.ReadBye(req, tx)
	} else {
		err = c.cli.ReadBye(req, tx)
	}
	if err != nil {
		l.reply(req, tx, 481, "Call Does Not Exist")
		return
	}
	c.end("they hung up")
}

func newCallID() string { return sip.GenerateTagN(16) }
