// Package voip is the server's one SIP line to VoIP.ms: it registers as the
// sub account, keeps the registration (and the NAT pinhole) alive, and sends
// and receives texts as SIP MESSAGE requests, and places and takes
// calls (calls.go; the audio itself is the media package's).
package voip

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/emiago/sipgo"
	"github.com/emiago/sipgo/sip"
	"github.com/icholy/digest"

	"main/config"
	"main/phone"
	"main/version"
)

const (
	// Asked-for registration lifetime; we refresh well before it ends.
	registerExpiry = 300
	// How often to poke the server so a home router keeps the UDP mapping.
	// Most NATs forget an idle UDP flow after 30–120 s.
	keepaliveEvery = 25 * time.Second
	retryEvery     = 30 * time.Second
	requestTimeout = 10 * time.Second
)

// State is the registration as the app shows it.
type State struct {
	// off (no SIP configured) | registering | registered | failed
	Status string    `json:"status"`
	Error  string    `json:"error,omitempty"`
	Since  time.Time `json:"since"`
	Server string    `json:"server"`
	User   string    `json:"user"`
	DID    string    `json:"did"`
	// Contact is the address VoIP.ms sends our calls and texts to.
	Contact string `json:"contact,omitempty"`
}

type Line struct {
	cfg config.SIP
	log *slog.Logger

	// OnText is an inbound SMS: from in E.164 (or as sent, if it isn't a
	// NANP number), and the SIP Call-ID, which is the same on a retransmit.
	OnText func(from, body, callID string)
	// OnCall is an inbound call, ringing. Return false to turn it away at
	// once (no app to ring); otherwise answer or hang it up.
	OnCall func(*Call) bool
	// OnState is every registration change.
	OnState func(State)

	ua     *sipgo.UserAgent
	srv    *sipgo.Server
	client *sipgo.Client
	conn   net.PacketConn // UDP only
	// kick asks Run to register again now (TLS: the connection dropped).
	kick chan struct{}
	// flow is the TLS connection's remote address, as the last REGISTER
	// saw it: VoIP.ms sends calls and texts down that connection.
	flow string
	aor  sip.Uri // sip:592487_monkey@newyork3.voip.ms

	mu      sync.Mutex
	state   State
	contact sip.Uri
	cseq    uint32
	callID  string
	// server is every address the POP's name resolves to; only requests
	// from these are handled.
	server map[string]bool
	calls  map[string]*Call // by SIP Call-ID
}

func New(cfg config.SIP, log *slog.Logger) *Line {
	l := &Line{cfg: cfg, log: log, kick: make(chan struct{}, 1)}
	l.state = State{Status: "off", Since: time.Now(), Server: cfg.Server, User: cfg.User, DID: cfg.DID}
	return l
}

func (l *Line) State() State {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.state
}

func (l *Line) setState(status, errText string) {
	l.mu.Lock()
	if l.state.Status == status && l.state.Error == errText {
		l.mu.Unlock()
		return
	}
	l.state.Status, l.state.Error, l.state.Since = status, errText, time.Now()
	l.state.Contact = l.contact.String()
	s := l.state
	l.mu.Unlock()
	if errText != "" {
		l.log.Warn("sip", "status", status, "error", errText)
	} else {
		l.log.Info("sip", "status", status, "contact", s.Contact)
	}
	if l.OnState != nil {
		l.OnState(s)
	}
}

// Run listens and keeps the line registered until ctx ends. Without SIP
// configured it just waits.
func (l *Line) Run(ctx context.Context) error {
	if !l.cfg.On() {
		<-ctx.Done()
		return nil
	}
	if err := l.start(ctx); err != nil {
		l.setState("failed", err.Error())
		return err
	}
	defer l.ua.Close()

	l.setState("registering", "")
	go l.keepalive(ctx)
	for {
		wait := retryEvery
		if expires, err := l.register(ctx); err != nil {
			if ctx.Err() != nil {
				break
			}
			l.setState("failed", err.Error())
		} else {
			l.setState("registered", "")
			wait = time.Duration(expires) * time.Second * 3 / 4
		}
		select {
		case <-ctx.Done():
		case <-time.After(wait):
			continue
		case <-l.kick:
			continue
		}
		break
	}
	// Unregister so VoIP.ms stops sending to an address that's going away.
	unreg, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	l.registerWithExpiry(unreg, 0)
	return nil
}

func (l *Line) start(ctx context.Context) error {
	if err := l.resolveServer(ctx); err != nil {
		return err
	}
	// Learn which local address routes to VoIP.ms (no packet is sent).
	var local net.IP
	if c, err := net.Dial("udp4", net.JoinHostPort(l.cfg.Server, strconv.Itoa(l.cfg.Port))); err == nil {
		local = c.LocalAddr().(*net.UDPAddr).IP
		c.Close()
	} else {
		return fmt.Errorf("can't reach %s: %w", l.cfg.Server, err)
	}

	if l.cfg.TLS() {
		return l.startTLS(local)
	}

	conn, err := net.ListenPacket("udp4", l.cfg.Listen)
	if err != nil {
		return fmt.Errorf("listen %s: %w", l.cfg.Listen, err)
	}
	l.conn = conn
	port := conn.LocalAddr().(*net.UDPAddr).Port

	l.ua, err = sipgo.NewUA(
		sipgo.WithUserAgent(l.cfg.User),
		sipgo.WithUserAgentHostname(l.cfg.Server),
	)
	if err != nil {
		return err
	}
	if err := l.newServer(); err != nil {
		return err
	}
	// Every request leaves from the listening socket, so replies, calls and
	// texts come back through the same NAT mapping.
	l.client, err = sipgo.NewClient(l.ua,
		sipgo.WithClientLogger(l.log),
		sipgo.WithClientHostname(local.String()),
		sipgo.WithClientConnectionAddr(conn.LocalAddr().String()),
		sipgo.WithClientNAT(),
	)
	if err != nil {
		return err
	}

	l.aor = sip.Uri{Scheme: "sip", User: l.cfg.User, Host: l.cfg.Server}
	l.contact = sip.Uri{Scheme: "sip", User: l.cfg.User, Host: local.String(), Port: port}
	l.callID = sip.GenerateTagN(24)

	go func() {
		if err := l.srv.ServeUDP(conn); err != nil && ctx.Err() == nil {
			l.log.Error("sip listener stopped", "error", err)
		}
	}()
	// Requests can only leave from the socket once the listener has added it
	// to the transport's pool; before that, sipgo would try to bind a second
	// socket to the same port.
	for i := 0; ; i++ {
		if c, _ := l.ua.TransportLayer().GetConnection("udp", conn.LocalAddr().String()); c != nil {
			break
		}
		if i == 200 {
			return errors.New("SIP listener didn't start")
		}
		time.Sleep(5 * time.Millisecond)
	}
	l.log.Info("sip listening", "addr", conn.LocalAddr().String(), "server", l.cfg.Server, "user", l.cfg.User)
	return nil
}

// newServer makes the SIP server side, for what VoIP.ms sends us.
func (l *Line) newServer() error {
	var err error
	l.srv, err = sipgo.NewServer(l.ua, sipgo.WithServerLogger(l.log))
	if err != nil {
		return err
	}
	l.srv.OnMessage(l.onMessage)
	l.srv.OnInvite(l.onInvite)
	l.srv.OnOptions(func(req *sip.Request, tx sip.ServerTransaction) { l.reply(req, tx, 200, "OK") })
	// A CANCEL for a ringing call is matched and answered by sipgo; one that
	// gets here is for a call we don't have.
	l.srv.OnCancel(func(req *sip.Request, tx sip.ServerTransaction) { l.reply(req, tx, 481, "Call Does Not Exist") })
	l.srv.OnBye(l.onBye)
	l.srv.OnAck(l.onAck)
	l.srv.OnNoRoute(func(req *sip.Request, tx sip.ServerTransaction) { l.reply(req, tx, 405, "Method Not Allowed") })
	return nil
}

// startTLS sets the line up for SIP over TLS: no socket of our own. The
// first request dials Server:Port (certificate checked against Server), and
// VoIP.ms sends calls and texts back down that same connection, which
// sipgo hands to our server side. If it drops, keepalive notices and we
// register again on a new one.
func (l *Line) startTLS(local net.IP) error {
	tc := &tls.Config{ServerName: l.cfg.Server, MinVersion: tls.VersionTLS12, CipherSuites: sipCiphers}
	if l.cfg.TLSCAFile != "" {
		pem, err := os.ReadFile(l.cfg.TLSCAFile)
		if err != nil {
			return fmt.Errorf("SIP TLS CA: %w", err)
		}
		tc.RootCAs = x509.NewCertPool()
		if !tc.RootCAs.AppendCertsFromPEM(pem) {
			return fmt.Errorf("SIP TLS CA %s: no certificates in it", l.cfg.TLSCAFile)
		}
	}
	var err error
	l.ua, err = sipgo.NewUA(
		sipgo.WithUserAgent(l.cfg.User),
		sipgo.WithUserAgentHostname(l.cfg.Server),
		sipgo.WithUserAgenTLSConfig(tc),
	)
	if err != nil {
		return err
	}
	if err := l.newServer(); err != nil {
		return err
	}
	l.client, err = sipgo.NewClient(l.ua,
		sipgo.WithClientLogger(l.log),
		sipgo.WithClientHostname(local.String()),
		sipgo.WithClientNAT(),
	)
	if err != nil {
		return err
	}
	l.aor = sip.Uri{Scheme: "sip", User: l.cfg.User, Host: l.cfg.Server}
	// The port is learned from the first REGISTER (Via received/rport);
	// VoIP.ms uses the connection itself either way.
	l.contact = sip.Uri{Scheme: "sip", User: l.cfg.User, Host: local.String(), UriParams: sip.HeaderParams{{K: "transport", V: "tls"}}}
	l.callID = sip.GenerateTagN(24)
	l.log.Info("sip over tls", "server", net.JoinHostPort(l.cfg.Server, strconv.Itoa(l.cfg.Port)), "user", l.cfg.User)
	return nil
}

// serverURI is a URI at the POP, with the transport we use.
func (l *Line) serverURI(user string) sip.Uri {
	u := sip.Uri{Scheme: "sip", User: user, Host: l.cfg.Server}
	if l.cfg.TLS() {
		u.UriParams = sip.HeaderParams{{K: "transport", V: "tls"}}
	}
	return u
}

// dest is where requests go: the POP, on the transport's port.
func (l *Line) dest() string { return net.JoinHostPort(l.cfg.Server, strconv.Itoa(l.cfg.Port)) }

func (l *Line) resolveServer(ctx context.Context) error {
	ips, err := net.DefaultResolver.LookupHost(ctx, l.cfg.Server)
	if err != nil {
		return fmt.Errorf("resolve %s: %w", l.cfg.Server, err)
	}
	m := map[string]bool{}
	for _, ip := range ips {
		m[ip] = true
	}
	l.mu.Lock()
	l.server = m
	l.mu.Unlock()
	return nil
}

// fromServer reports whether req came from VoIP.ms. Our SIP port may be open
// to the internet, and SIP scanners send fake INVITEs and MESSAGEs all day.
func (l *Line) fromServer(req *sip.Request) bool {
	host, _, err := net.SplitHostPort(req.Source())
	if err != nil {
		return false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.server[host]
}

func (l *Line) register(ctx context.Context) (int, error) {
	return l.registerWithExpiry(ctx, registerExpiry)
}

// registerWithExpiry sends REGISTER (expiry 0 unregisters) and returns the
// lifetime the server granted. Behind NAT the server tells us the address it
// saw (Via received/rport); if that differs from our Contact, it registers
// again with that one, so calls and texts are sent somewhere that reaches us.
func (l *Line) registerWithExpiry(ctx context.Context, expiry int) (int, error) {
	for attempt := 0; attempt < 2; attempt++ {
		res, err := l.do(ctx, l.newRegister(expiry))
		if err != nil {
			return 0, err
		}
		if res.StatusCode != 200 {
			return 0, statusError(res)
		}
		if expiry == 0 {
			return 0, nil
		}
		if attempt == 0 && l.learnPublicContact(res) {
			continue
		}
		if l.cfg.TLS() {
			l.mu.Lock()
			l.flow = res.Source()
			l.mu.Unlock()
		}
		return grantedExpiry(res, expiry), nil
	}
	return 0, errors.New("registration didn't settle on a contact address")
}

func (l *Line) newRegister(expiry int) *sip.Request {
	l.mu.Lock()
	l.cseq++
	cseq, contact := l.cseq, l.contact
	l.mu.Unlock()

	req := sip.NewRequest(sip.REGISTER, l.serverURI(""))
	req.AppendHeader(l.from())
	req.AppendHeader(&sip.ToHeader{Address: l.aor})
	callID := sip.CallIDHeader(l.callID)
	req.AppendHeader(&callID)
	req.AppendHeader(&sip.CSeqHeader{SeqNo: cseq, MethodName: sip.REGISTER})
	req.AppendHeader(&sip.ContactHeader{Address: contact})
	req.AppendHeader(sip.NewHeader("Expires", strconv.Itoa(expiry)))
	req.AppendHeader(sip.NewHeader("User-Agent", "sippy-cup/"+version.Version))
	req.SetDestination(l.dest())
	return req
}

// learnPublicContact moves our Contact to the address the server saw us
// at, and reports whether it changed.
func (l *Line) learnPublicContact(res *sip.Response) bool {
	via := res.Via()
	if via == nil {
		return false
	}
	host, _ := via.Params.Get("received")
	port, _ := via.Params.Get("rport")
	p, _ := strconv.Atoi(port)
	if host == "" && p == 0 {
		return false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	next := l.contact
	if host != "" {
		next.Host = host
	}
	if p > 0 {
		next.Port = p
	}
	if next.Host == l.contact.Host && next.Port == l.contact.Port {
		return false
	}
	l.log.Info("sip: behind NAT, using public contact", "contact", next.String())
	l.contact = next
	return true
}

func grantedExpiry(res *sip.Response, asked int) int {
	if h := res.GetHeader("Expires"); h != nil {
		if n, err := strconv.Atoi(strings.TrimSpace(h.Value())); err == nil && n > 0 {
			return n
		}
	}
	if c := res.Contact(); c != nil {
		if v, ok := c.Params.Get("expires"); ok {
			if n, err := strconv.Atoi(v); err == nil && n > 0 {
				return n
			}
		}
	}
	return asked
}

// keepalive sends OPTIONS to the server, so the NAT mapping for our socket
// never goes idle between registrations.
func (l *Line) keepalive(ctx context.Context) {
	t := time.NewTicker(keepaliveEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		// TLS: if the connection VoIP.ms knows us by is gone, it can't
		// reach us until we register on a new one, so do that now.
		if l.cfg.TLS() && l.flowGone() {
			l.log.Warn("sip: tls connection dropped, registering again")
			select {
			case l.kick <- struct{}{}:
			default:
			}
			continue
		}
		req := sip.NewRequest(sip.OPTIONS, l.serverURI(""))
		req.AppendHeader(l.from())
		req.AppendHeader(&sip.ToHeader{Address: sip.Uri{Scheme: "sip", Host: l.cfg.Server}})
		req.SetDestination(l.dest())
		c, cancel := context.WithTimeout(ctx, requestTimeout)
		_, _ = l.client.Do(c, req)
		cancel()
	}
}

// flowGone reports whether the TLS connection the last REGISTER used is no
// longer open.
func (l *Line) flowGone() bool {
	l.mu.Lock()
	flow := l.flow
	l.mu.Unlock()
	if flow == "" {
		return false
	}
	c, _ := l.ua.TransportLayer().GetConnection("tls", flow)
	return c == nil
}

// do sends req and answers one digest challenge (401/407) with our
// credentials. The digest is over the full request URI, which is what
// Asterisk (VoIP.ms) checks.
func (l *Line) do(ctx context.Context, req *sip.Request) (*sip.Response, error) {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	res, err := l.client.Do(ctx, req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode != 401 && res.StatusCode != 407 {
		return res, nil
	}
	challenge, answer := "WWW-Authenticate", "Authorization"
	if res.StatusCode == 407 {
		challenge, answer = "Proxy-Authenticate", "Proxy-Authorization"
	}
	h := res.GetHeader(challenge)
	if h == nil {
		return res, nil
	}
	chal, err := digest.ParseChallenge(h.Value())
	if err != nil {
		return nil, fmt.Errorf("bad challenge: %w", err)
	}
	chal.Algorithm = strings.ToUpper(chal.Algorithm)
	cred, err := digest.Digest(chal, digest.Options{
		Method:   req.Method.String(),
		URI:      req.Recipient.String(),
		Username: l.cfg.User,
		Password: l.cfg.Password,
	})
	if err != nil {
		return nil, err
	}
	again := req.Clone()
	again.RemoveHeader("Via")
	again.RemoveHeader(answer)
	again.AppendHeader(sip.NewHeader(answer, cred.String()))
	if cs := again.CSeq(); cs != nil {
		cs.SeqNo++
		if req.Method == sip.REGISTER {
			l.mu.Lock()
			l.cseq = cs.SeqNo
			l.mu.Unlock()
		}
	}
	res, err = l.client.Do(ctx, again, sipgo.ClientRequestAddVia)
	if err != nil {
		return nil, err
	}
	if res.StatusCode == 401 || res.StatusCode == 407 || res.StatusCode == 403 {
		return nil, errors.New("VoIP.ms refused the sub account's username or password (" + strconv.Itoa(int(res.StatusCode)) + ")")
	}
	return res, nil
}

func statusError(res *sip.Response) error {
	return fmt.Errorf("VoIP.ms answered %d %s", res.StatusCode, res.Reason)
}

func (l *Line) reply(req *sip.Request, tx sip.ServerTransaction, code int, reason string) {
	res := sip.NewResponseFromRequest(req, code, reason, nil)
	if err := tx.Respond(res); err != nil {
		l.log.Debug("sip respond", "error", err)
	}
}

func callerOf(req *sip.Request) string {
	f := req.From()
	if f == nil || f.Address.User == "" {
		return "anonymous"
	}
	if n, ok := phone.Normalize(f.Address.User); ok {
		return n
	}
	return f.Address.User
}

// from is our From header with a fresh tag.
func (l *Line) from() *sip.FromHeader {
	h := &sip.FromHeader{Address: l.aor}
	h.Params.Add("tag", sip.GenerateTagN(10))
	return h
}

// sipCiphers are the TLS 1.2 suites we offer the POP (TLS 1.3 ones aren't
// configurable, and come first anyway). Forward-secret ECDHE first; then RSA
// key exchange, which Go leaves out by default but VoIP.ms's POPs need: as
// of Dec 2026 they take only TLS 1.2 with RSA key exchange (AES-GCM, or
// AES-CBC). The certificate is still checked either way.
var sipCiphers = []uint16{
	tls.TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256,
	tls.TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256,
	tls.TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384,
	tls.TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384,
	tls.TLS_ECDHE_ECDSA_WITH_CHACHA20_POLY1305_SHA256,
	tls.TLS_ECDHE_RSA_WITH_CHACHA20_POLY1305_SHA256,
	tls.TLS_RSA_WITH_AES_256_GCM_SHA384,
	tls.TLS_RSA_WITH_AES_128_GCM_SHA256,
}
