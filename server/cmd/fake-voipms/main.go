// fake-voipms stands in for VoIP.ms on your own machine, so calls and texts
// can be tried end to end without the real account (or its per-minute
// bill). Point the server at it:
//
//	SIPPYCUP_SIP_SERVER=127.0.0.1 SIPPYCUP_SIP_PORT=15060 SIPPYCUP_SIP_USER=test \
//	SIPPYCUP_SIP_PASSWORD=test SIPPYCUP_DID=5185953475 run-sippycup
//	go run ./cmd/fake-voipms
//
// It accepts any registration (any number of lines), answers every outbound
// call after a second of ringing and plays a tone into it, and is driven
// over HTTP. ?to= is the SIP user of the line to ring or text (default the
// first by name):
//
//	curl -X POST 'localhost:15080/ring?from=5185550123'   a phone calls you
//	curl -X POST 'localhost:15080/ring?from=5185550123&to=fake2'
//	curl -X POST 'localhost:15080/text?from=5185550123&body=hi'
//	curl -X POST localhost:15080/hangup                   the phone hangs up
//	curl localhost:15080/stats                            what it has heard
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/emiago/sipgo"
	"github.com/emiago/sipgo/sip"
	"github.com/pion/rtp"
)

type fake struct {
	client *sipgo.Client
	addr   string

	mu sync.Mutex
	// contacts is every registered line, by SIP user (users: sorted).
	contacts map[string]sip.Uri
	users    []string
	// calls in progress, by SIP Call-ID (as many at once as you like).
	calls map[string]*activeCall
	log   []string

	rtpIn, rtpOut atomic.Int64
	dtmf          atomic.Int64
}

type activeCall struct {
	id        string
	direction string
	peer      string
	conn      *net.UDPConn
	stop      chan struct{}
	inbound   *sipgo.DialogClientSession // we called the server
	outbound  *sipgo.DialogServerSession // the server called us
}

func main() {
	sipAddr := flag.String("sip", "127.0.0.1:15060", "SIP listen address")
	httpAddr := flag.String("http", "127.0.0.1:15080", "control API")
	flag.Parse()

	ua, _ := sipgo.NewUA(sipgo.WithUserAgent("fake-voipms"))
	conn, err := net.ListenPacket("udp4", *sipAddr)
	if err != nil {
		log.Fatal(err)
	}
	f := &fake{addr: *sipAddr, contacts: map[string]sip.Uri{}, calls: map[string]*activeCall{}}
	f.client, _ = sipgo.NewClient(ua, sipgo.WithClientConnectionAddr(*sipAddr))
	srv, _ := sipgo.NewServer(ua)
	host, portS, _ := net.SplitHostPort(*sipAddr)
	port, _ := strconv.Atoi(portS)
	me := sip.ContactHeader{Address: sip.Uri{Scheme: "sip", Host: host, Port: port}}
	dua := &sipgo.DialogUA{Client: f.client, ContactHDR: me}

	srv.OnRegister(func(req *sip.Request, tx sip.ServerTransaction) {
		c := req.Contact().Address
		user := req.From().Address.User
		f.mu.Lock()
		if _, ok := f.contacts[user]; !ok {
			f.users = append(f.users, user)
			sort.Strings(f.users)
		}
		f.contacts[user] = c
		f.mu.Unlock()
		f.note("REGISTER %s", c.String())
		res := sip.NewResponseFromRequest(req, 200, "OK", nil)
		res.AppendHeader(sip.NewHeader("Expires", "300"))
		_ = tx.Respond(res)
	})
	srv.OnOptions(func(req *sip.Request, tx sip.ServerTransaction) {
		_ = tx.Respond(sip.NewResponseFromRequest(req, 200, "OK", nil))
	})
	srv.OnMessage(func(req *sip.Request, tx sip.ServerTransaction) {
		f.note("text from %s to %s: %s", req.From().Address.User, req.Recipient.User, req.Body())
		_ = tx.Respond(sip.NewResponseFromRequest(req, 202, "Accepted", nil))
	})
	// The server places a call: ring for a second, answer, play a tone. Any
	// number at once, like the real thing.
	srv.OnInvite(func(req *sip.Request, tx sip.ServerTransaction) {
		dlg, err := dua.ReadInvite(req, tx)
		if err != nil {
			return
		}
		f.note("call from %s to %s", req.From().Address.User, req.Recipient.User)
		_ = dlg.Respond(180, "Ringing", nil)
		time.Sleep(time.Second)
		c, sdp, err := f.media(req.Body())
		if err != nil {
			f.note("bad SDP: %v", err)
			_ = dlg.Respond(488, "Not Acceptable Here", nil)
			return
		}
		c.id, c.direction, c.peer, c.outbound = req.CallID().Value(), "out", req.Recipient.User, dlg
		f.setCall(c)
		if err := dlg.RespondSDP(sdp); err != nil {
			f.note("answer: %v", err)
			return
		}
		<-dlg.Context().Done()
		f.endCall(c, "the app hung up")
	})
	srv.OnAck(func(req *sip.Request, tx sip.ServerTransaction) {
		f.mu.Lock()
		c := f.calls[req.CallID().Value()]
		f.mu.Unlock()
		if c != nil && c.outbound != nil {
			_ = c.outbound.ReadAck(req, tx)
		}
	})
	srv.OnBye(func(req *sip.Request, tx sip.ServerTransaction) {
		f.mu.Lock()
		c := f.calls[req.CallID().Value()]
		f.mu.Unlock()
		switch {
		case c == nil:
			_ = tx.Respond(sip.NewResponseFromRequest(req, 481, "Call Does Not Exist", nil))
		case c.outbound != nil:
			_ = c.outbound.ReadBye(req, tx)
		default:
			_ = c.inbound.ReadBye(req, tx)
			f.endCall(c, "the app hung up")
		}
	})
	go func() { log.Fatal(srv.ServeUDP(conn)) }()

	http.HandleFunc("/ring", func(w http.ResponseWriter, r *http.Request) { f.ring(w, r, dua) })
	http.HandleFunc("/text", f.text)
	http.HandleFunc("/hangup", f.hangup)
	http.HandleFunc("/stats", f.stats)
	log.Printf("fake VoIP.ms: SIP on %s, control on http://%s", *sipAddr, *httpAddr)
	log.Fatal(http.ListenAndServe(*httpAddr, nil))
}

func (f *fake) note(format string, args ...any) {
	s := fmt.Sprintf(format, args...)
	log.Print(s)
	f.mu.Lock()
	f.log = append(f.log, time.Now().Format("15:04:05 ")+s)
	f.mu.Unlock()
}

func (f *fake) setCall(c *activeCall) {
	f.mu.Lock()
	f.calls[c.id] = c
	f.mu.Unlock()
}

func (f *fake) endCall(c *activeCall, why string) {
	f.mu.Lock()
	if f.calls[c.id] == c {
		delete(f.calls, c.id)
	}
	f.mu.Unlock()
	select {
	case <-c.stop:
		return
	default:
	}
	close(c.stop)
	c.conn.Close()
	f.note("call ended: %s (heard %d packets, %d DTMF)", why, f.rtpIn.Load(), f.dtmf.Load())
}

// media opens an RTP socket, plays a 400 Hz tone to the address in the
// other side's SDP (or nowhere yet, for an offer), counts what comes back,
// and returns our SDP.
func (f *fake) media(theirSDP []byte) (*activeCall, []byte, error) {
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		return nil, nil, err
	}
	c := &activeCall{conn: conn, stop: make(chan struct{})}
	var dest atomic.Pointer[net.UDPAddr]
	if theirSDP != nil {
		if a := sdpAddr(theirSDP); a != nil {
			dest.Store(a)
		}
	}
	go func() {
		buf := make([]byte, 1500)
		var p rtp.Packet
		for {
			n, from, err := conn.ReadFromUDP(buf)
			if err != nil {
				return
			}
			if dest.Load() == nil {
				dest.Store(from)
			}
			if p.Unmarshal(buf[:n]) == nil {
				if p.PayloadType == 0 {
					f.rtpIn.Add(1)
				} else if p.PayloadType >= 96 {
					f.dtmf.Add(1)
				}
			}
		}
	}()
	go func() {
		tone := ulawTone()
		t := time.NewTicker(20 * time.Millisecond)
		defer t.Stop()
		for seq := uint16(1); ; seq++ {
			select {
			case <-c.stop:
				return
			case <-t.C:
			}
			d := dest.Load()
			if d == nil {
				continue
			}
			p := rtp.Packet{Header: rtp.Header{Version: 2, PayloadType: 0, SequenceNumber: seq, Timestamp: uint32(seq) * 160, SSRC: 0xfeed}, Payload: tone}
			raw, _ := p.Marshal()
			if _, err := conn.WriteToUDP(raw, d); err == nil {
				f.rtpOut.Add(1)
			}
		}
	}()
	port := conn.LocalAddr().(*net.UDPAddr).Port
	sdp := fmt.Sprintf("v=0\r\no=fake 1 1 IN IP4 127.0.0.1\r\ns=fake\r\nc=IN IP4 127.0.0.1\r\nt=0 0\r\nm=audio %d RTP/AVP 0 101\r\na=rtpmap:0 PCMU/8000\r\na=rtpmap:101 telephone-event/8000\r\na=sendrecv\r\n", port)
	return c, []byte(sdp), nil
}

func sdpAddr(sdp []byte) *net.UDPAddr {
	var ip string
	var port int
	for _, l := range strings.Split(string(sdp), "\n") {
		l = strings.TrimSpace(l)
		if strings.HasPrefix(l, "c=IN IP4 ") {
			ip = strings.TrimPrefix(l, "c=IN IP4 ")
		}
		if strings.HasPrefix(l, "m=audio ") {
			port, _ = strconv.Atoi(strings.Fields(l)[1])
		}
	}
	if ip == "" || port == 0 {
		return nil
	}
	return &net.UDPAddr{IP: net.ParseIP(ip), Port: port}
}

// ulawTone is one 20 ms frame of a 400 Hz tone in G.711 µ-law.
func ulawTone() []byte {
	out := make([]byte, 160)
	for i := range out {
		// 8000/400 = 20 samples per cycle; a triangle wave is plenty.
		phase := i % 20
		v := phase
		if phase >= 10 {
			v = 20 - phase
		}
		out[i] = linearToUlaw(int16((v - 5) * 1600))
	}
	return out
}

func linearToUlaw(s int16) byte {
	const bias, clip = 0x84, 32635
	sign := byte(0)
	x := int(s)
	if x < 0 {
		x, sign = -x, 0x80
	}
	if x > clip {
		x = clip
	}
	x += bias
	exp := 7
	for mask := 0x4000; x&mask == 0 && exp > 0; mask >>= 1 {
		exp--
	}
	mant := (x >> (exp + 3)) & 0x0f
	return ^(sign | byte(exp<<4) | byte(mant))
}

// target is the line a ring or text goes to: ?to=<SIP user>, default the
// first by name.
func (f *fake) target(w http.ResponseWriter, r *http.Request) (*sip.Uri, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	user := r.URL.Query().Get("to")
	if user == "" && len(f.users) > 0 {
		user = f.users[0]
	}
	c, ok := f.contacts[user]
	if !ok {
		http.Error(w, fmt.Sprintf("no line %q registered (have %v)", user, f.users), http.StatusConflict)
		return nil, false
	}
	return &c, true
}

// ring has a phone call one of the server's lines.
func (f *fake) ring(w http.ResponseWriter, r *http.Request, dua *sipgo.DialogUA) {
	contact, ok := f.target(w, r)
	if !ok {
		return
	}
	from := r.URL.Query().Get("from")
	if from == "" {
		from = "15185550123"
	}
	c, sdp, err := f.media(nil)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	c.direction, c.peer = "in", from
	fromH := &sip.FromHeader{Address: sip.Uri{Scheme: "sip", User: from, Host: "127.0.0.1"}}
	fromH.Params.Add("tag", sip.GenerateTagN(8))
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	dlg, err := dua.Invite(ctx, *contact, sdp, fromH, sip.NewHeader("Content-Type", "application/sdp"))
	if err != nil {
		cancel()
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	c.id, c.inbound = dlg.InviteRequest.CallID().Value(), dlg
	f.setCall(c)
	f.note("ringing the server from %s", from)
	w.WriteHeader(http.StatusAccepted)
	go func() {
		defer cancel()
		if err := dlg.WaitAnswer(ctx, sipgo.AnswerOptions{}); err != nil {
			f.endCall(c, "not answered: "+err.Error())
			return
		}
		_ = dlg.Ack(ctx)
		f.note("answered")
		<-dlg.Context().Done()
		f.endCall(c, "ended")
	}()
}

// hangup ends a call: the one with ?peer= (the caller's or called number),
// else any one.
func (f *fake) hangup(w http.ResponseWriter, r *http.Request) {
	peer := r.URL.Query().Get("peer")
	f.mu.Lock()
	var c *activeCall
	for _, x := range f.calls {
		if peer == "" || x.peer == peer {
			c = x
			break
		}
	}
	f.mu.Unlock()
	if c == nil {
		http.Error(w, "no call", http.StatusConflict)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if c.inbound != nil {
		_ = c.inbound.Bye(ctx)
	} else {
		_ = c.outbound.Bye(ctx)
	}
	f.endCall(c, "the phone hung up")
	w.WriteHeader(http.StatusOK)
}

func (f *fake) text(w http.ResponseWriter, r *http.Request) {
	contact, ok := f.target(w, r)
	if !ok {
		return
	}
	req := sip.NewRequest(sip.MESSAGE, *contact)
	req.AppendHeader(sip.NewHeader("Content-Type", "text/plain"))
	req.SetBody([]byte(r.URL.Query().Get("body")))
	fromH := &sip.FromHeader{Address: sip.Uri{Scheme: "sip", User: r.URL.Query().Get("from"), Host: "127.0.0.1"}}
	fromH.Params.Add("tag", sip.GenerateTagN(8))
	req.AppendHeader(fromH)
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	res, err := f.client.Do(ctx, req)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	fmt.Fprintln(w, res.StatusCode)
}

func (f *fake) stats(w http.ResponseWriter, _ *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var call any
	calls := []map[string]string{}
	for _, c := range f.calls {
		calls = append(calls, map[string]string{"direction": c.direction, "peer": c.peer})
	}
	if len(calls) > 0 {
		call = calls[0]
	}
	_ = json.NewEncoder(w).Encode(map[string]any{
		"registered": f.users, "call": call, "calls": calls,
		"rtpIn": f.rtpIn.Load(), "rtpOut": f.rtpOut.Load(), "dtmf": f.dtmf.Load(), "log": f.log,
	})
}
