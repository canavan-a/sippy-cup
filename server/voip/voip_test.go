package voip

import (
	"context"
	"io"
	"log/slog"
	"net"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/emiago/sipgo"
	"github.com/emiago/sipgo/sip"
	"github.com/icholy/digest"

	"main/config"
)

// fakeVoIPms is a registrar on loopback that challenges like Asterisk: a 401
// first, then checks the digest against the full request URI.
type fakeVoIPms struct {
	t      *testing.T
	ua     *sipgo.UserAgent
	srv    *sipgo.Server
	client *sipgo.Client
	port   int

	mu       sync.Mutex
	contact  *sip.Uri
	texts    []string
	badAuths int
}

const (
	testUser = "592487_monkey"
	testPass = "s3cret"
)

func newFake(t *testing.T, setup ...func(*fakeVoIPms)) *fakeVoIPms {
	t.Helper()
	conn, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeVoIPms{t: t, port: conn.LocalAddr().(*net.UDPAddr).Port}
	f.ua, _ = sipgo.NewUA(sipgo.WithUserAgent("voipms"))
	f.srv, _ = sipgo.NewServer(f.ua)
	f.client, _ = sipgo.NewClient(f.ua, sipgo.WithClientConnectionAddr(conn.LocalAddr().String()))
	f.handle(setup)
	go func() { _ = f.srv.ServeUDP(conn) }()
	t.Cleanup(func() { f.ua.Close() })
	return f
}

// handle answers REGISTER, MESSAGE and OPTIONS like VoIP.ms.
func (f *fakeVoIPms) handle(setup []func(*fakeVoIPms)) {
	srv := f.srv
	srv.OnRegister(func(req *sip.Request, tx sip.ServerTransaction) {
		if !f.authorized(req, tx) {
			return
		}
		f.mu.Lock()
		c := req.Contact().Address
		f.contact = &c
		f.mu.Unlock()
		res := sip.NewResponseFromRequest(req, 200, "OK", nil)
		res.AppendHeader(sip.NewHeader("Expires", "120"))
		_ = tx.Respond(res)
	})
	srv.OnMessage(func(req *sip.Request, tx sip.ServerTransaction) {
		if !f.authorized(req, tx) {
			return
		}
		f.mu.Lock()
		f.texts = append(f.texts, req.Recipient.User+": "+string(req.Body()))
		f.mu.Unlock()
		_ = tx.Respond(sip.NewResponseFromRequest(req, 202, "Accepted", nil))
	})
	srv.OnOptions(func(req *sip.Request, tx sip.ServerTransaction) {
		_ = tx.Respond(sip.NewResponseFromRequest(req, 200, "OK", nil))
	})
	for _, s := range setup {
		s(f)
	}
}

func (f *fakeVoIPms) authorized(req *sip.Request, tx sip.ServerTransaction) bool {
	return f.authorizedAs(req, tx, "")
}

// authorizedAs challenges with 401, or with 407 when kind is "Proxy" (as
// Asterisk does for INVITE).
func (f *fakeVoIPms) authorizedAs(req *sip.Request, tx sip.ServerTransaction, kind string) bool {
	chal := &digest.Challenge{Realm: "voip.ms", Nonce: "abc123", Algorithm: "MD5"}
	answer, challenge, code := "Authorization", "WWW-Authenticate", 401
	if kind == "Proxy" {
		answer, challenge, code = "Proxy-Authorization", "Proxy-Authenticate", 407
	}
	h := req.GetHeader(answer)
	if h == nil {
		res := sip.NewResponseFromRequest(req, code, "Unauthorized", nil)
		res.AppendHeader(sip.NewHeader(challenge, chal.String()))
		_ = tx.Respond(res)
		return false
	}
	cred, err := digest.ParseCredentials(h.Value())
	if err == nil {
		want, _ := digest.Digest(chal, digest.Options{Method: req.Method.String(), URI: cred.URI, Username: testUser, Password: testPass})
		if cred.URI == req.Recipient.String() && cred.Username == testUser && cred.Response == want.Response {
			return true
		}
	}
	f.mu.Lock()
	f.badAuths++
	f.mu.Unlock()
	_ = tx.Respond(sip.NewResponseFromRequest(req, 403, "Forbidden", nil))
	return false
}

// sendText delivers an inbound SMS to whatever contact registered.
func (f *fakeVoIPms) sendText(from, body string) (*sip.Response, error) {
	f.mu.Lock()
	contact := *f.contact
	f.mu.Unlock()
	req := sip.NewRequest(sip.MESSAGE, contact)
	req.AppendHeader(sip.NewHeader("Content-Type", "text/plain"))
	req.SetBody([]byte(body))
	fromH := &sip.FromHeader{Address: sip.Uri{Scheme: "sip", User: from, Host: "127.0.0.1"}}
	fromH.Params.Add("tag", "x1")
	req.AppendHeader(fromH)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return f.client.Do(ctx, req)
}

func startLine(t *testing.T, f *fakeVoIPms, password string, setup ...func(*Line)) (*Line, chan State) {
	t.Helper()
	cfg := config.SIP{
		Server: "127.0.0.1", Port: f.port, User: testUser, Password: password,
		DID: "+15185953475", Listen: "127.0.0.1:0",
	}
	l := New(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	states := make(chan State, 16)
	l.OnState = func(s State) { states <- s }
	for _, s := range setup {
		s(l)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _ = l.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	return l, states
}

func waitState(t *testing.T, states chan State, want string) State {
	t.Helper()
	timeout := time.After(5 * time.Second)
	for {
		select {
		case s := <-states:
			t.Logf("state %s %s", s.Status, s.Error)
			if s.Status == want {
				return s
			}
		case <-timeout:
			t.Fatalf("never reached %q", want)
		}
	}
}

func TestRegisterAndText(t *testing.T) {
	f := newFake(t)
	l, states := startLine(t, f, testPass)
	s := waitState(t, states, "registered")
	if s.Contact == "" {
		t.Fatal("no contact")
	}

	// Outbound: a long text goes out as several MESSAGEs, to 1 + 10 digits.
	got := make(chan string, 4)
	l.OnText = func(from, body, callID string) { got <- from + ": " + body }
	long := ""
	for len(long) < 200 {
		long += "word "
	}
	if err := l.SendText(context.Background(), "+15185550001", long); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	n, first := len(f.texts), f.texts[0][:12]
	f.mu.Unlock()
	if n != 2 || first != "15185550001:" {
		t.Fatalf("fake got %d texts, first %q", n, first)
	}

	// Inbound: VoIP.ms sends a MESSAGE to our contact.
	res, err := f.sendText("15185550002", "hello from a phone")
	if err != nil || res.StatusCode != 200 {
		t.Fatalf("inbound MESSAGE: %v %v", res, err)
	}
	select {
	case g := <-got:
		if g != "+15185550002: hello from a phone" {
			t.Fatalf("OnText got %q", g)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("OnText never fired")
	}
	if f.badAuths != 0 {
		t.Fatalf("%d bad digests", f.badAuths)
	}
}

func TestWrongPassword(t *testing.T) {
	f := newFake(t)
	l, states := startLine(t, f, "wrong")
	s := waitState(t, states, "failed")
	if s.Error == "" {
		t.Fatal("no error text")
	}
	if err := l.SendText(context.Background(), "+15185550001", "hi"); err == nil {
		t.Fatal("sent while unregistered")
	}
}

// A MESSAGE from anywhere but the server's address is refused.
func TestStrangerRefused(t *testing.T) {
	f := newFake(t)
	l, states := startLine(t, f, testPass)
	contact := waitState(t, states, "registered").Contact
	fired := make(chan struct{}, 1)
	l.OnText = func(string, string, string) { fired <- struct{}{} }

	// Pretend the server lives at another address, then deliver.
	l.mu.Lock()
	l.server = map[string]bool{"192.0.2.1": true}
	l.mu.Unlock()
	var u sip.Uri
	_ = sip.ParseUri(contact, &u)
	res, err := f.sendText("15185550002", "spoofed")
	if err != nil || res.StatusCode != 403 {
		t.Fatalf("want 403, got %v %v (contact %s:%s)", res, err, u.Host, strconv.Itoa(u.Port))
	}
	select {
	case <-fired:
		t.Fatal("stranger's text was accepted")
	case <-time.After(200 * time.Millisecond):
	}
}
