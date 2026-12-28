// Package media joins a call's two audio legs: RTP to and from VoIP.ms on a
// plain UDP socket, and WebRTC to and from the app.
//
// Both legs speak G.711 µ-law (PCMU), so audio is passed through untouched:
// no decoding, no mixing, no added delay. Each way, packets are renumbered
// into one unbroken stream (restamper), so ringback, early media and the call
// follow on from each other, and DTMF (RFC 4733) can be spliced in.
package media

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pion/ice/v4"
	"github.com/pion/rtp"
	"github.com/pion/srtp/v3"
	"github.com/pion/webrtc/v4"
)

const (
	pcmu        = 0
	frame       = 160 // 20 ms at 8 kHz
	ulawSilence = 0xFF
)

// Config is how the server reaches the outside world for media.
type Config struct {
	// RTPMin..RTPMax is the UDP range for the VoIP.ms leg.
	RTPMin, RTPMax int
	// WebRTCPort is the one UDP port every call's app leg shares (0: any
	// free port, for tests). It listens on every interface, loopback included,
	// which is how audio relayed by our own TURN server (turnserver) gets in.
	WebRTCPort int
	// STUN servers the app leg uses to find its public address.
	STUN []string
	// PublicIP, if set, is the address announced to the apps for the app leg:
	// where WebRTCPort is reachable from outside (Super Matrix's UDP bridge,
	// or a 1:1 NAT).
	PublicIP string
	// WebRTCPublicPort, if set, is the port announced with PublicIP when it
	// differs from WebRTCPort: a Super Matrix public UDP bridge on the same
	// box, which owns that port and leads to WebRTCPort on loopback.
	WebRTCPublicPort int
	// IncludeLoopback offers 127.0.0.1 as a candidate too (tests only).
	IncludeLoopback bool
	// RTPPublicPort, if set, puts the VoIP.ms leg behind a Super Matrix public
	// bridge with a port range: RTPMin..RTPMax are bound on 127.0.0.1 only,
	// and each call's SDP gives PublicIP and RTPPublicPort + (its port -
	// RTPMin), the bridge's port for it. We then never send first: VoIP.ms
	// sends to the bridge, and we answer whoever reaches us through it.
	RTPPublicPort int
}

type Engine struct {
	cfg Config
	api *webrtc.API
	log *slog.Logger
	udp *net.UDPConn // the shared app-leg port

	mu   sync.Mutex
	used map[int]bool
}

func NewEngine(cfg Config, log *slog.Logger) (*Engine, error) {
	m := &webrtc.MediaEngine{}
	// PCMU only: the browser has it, VoIP.ms has it, so nothing is transcoded.
	if err := m.RegisterCodec(webrtc.RTPCodecParameters{
		RTPCodecCapability: webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypePCMU, ClockRate: 8000, Channels: 1},
		PayloadType:        pcmu,
	}, webrtc.RTPCodecTypeAudio); err != nil {
		return nil, err
	}
	// Every call's app leg on one UDP port (ICE tells calls apart), bound to
	// every interface: the public one, and loopback, where our TURN relay
	// delivers. The same setup as uup-chat's media server.
	udp, err := net.ListenUDP("udp4", &net.UDPAddr{Port: cfg.WebRTCPort})
	if err != nil {
		return nil, fmt.Errorf("webrtc port %d: %w", cfg.WebRTCPort, err)
	}
	se := webrtc.SettingEngine{}
	se.SetICEUDPMux(webrtc.NewICEUDPMux(nil, udp))
	se.SetNetworkTypes([]webrtc.NetworkType{webrtc.NetworkTypeUDP4})
	if cfg.PublicIP != "" {
		se.SetNAT1To1IPs([]string{cfg.PublicIP}, webrtc.ICECandidateTypeHost)
	}
	se.SetIncludeLoopbackCandidate(cfg.IncludeLoopback)
	// No mDNS: our candidates are real addresses.
	se.SetICEMulticastDNSMode(ice.MulticastDNSModeDisabled)
	return &Engine{
		cfg:  cfg,
		api:  webrtc.NewAPI(webrtc.WithMediaEngine(m), webrtc.WithSettingEngine(se)),
		log:  log,
		udp:  udp,
		used: map[int]bool{},
	}, nil
}

// WebRTCPort is the app-leg UDP port actually in use.
func (e *Engine) WebRTCPort() int { return e.udp.LocalAddr().(*net.UDPAddr).Port }

// Close releases the app-leg port. Close every bridge first.
func (e *Engine) Close() error { return e.udp.Close() }

// Bridge is one call's media.
type Bridge struct {
	e    *Engine
	pc   *webrtc.PeerConnection
	out  *webrtc.TrackLocalStaticRTP // to the app
	conn *net.UDPConn                // the VoIP.ms leg
	port int
	// offers takes one app offer at a time (AnswerApp, Reconnect).
	offers sync.Mutex
	opened time.Time

	mu      sync.Mutex
	remote  *net.UDPAddr // where VoIP.ms wants our RTP
	latched bool         // remote learned from what actually arrives
	dtmfPT  uint8
	ssrc    uint32
	toLine  restamper // numbers what we send VoIP.ms
	toApp   restamper // numbers what we send the app
	theirs  bool      // VoIP.ms's own audio has started: no more ringback

	// SRTP (UseSRTP): our key (enc), VoIP.ms's (dec), and whether our SDP
	// went first (an offer) or answers theirs.
	srtp      bool
	local     Crypto
	remoteKey []byte
	enc       *srtp.Context
	dec       *srtp.Context
	offered   bool
	closed    bool
	ringStop  chan struct{} // the ringback playing to the app, if any
	ringing   bool          // it's playing now
	answered  bool
	rec       *Recorder // the recording under way, if any

	fromVoIPms, fromApp, sentVoIPms, forged atomic.Int64 // packet counts, logged at the end
	OnFailed                                func()       // the app leg died (ICE failed, the app went away)
}

// NewBridge opens the VoIP.ms side's socket and the app side's peer
// connection.
func (e *Engine) NewBridge() (*Bridge, error) {
	conn, port, err := e.listen()
	if err != nil {
		return nil, err
	}
	var ice []webrtc.ICEServer
	if len(e.cfg.STUN) > 0 {
		ice = []webrtc.ICEServer{{URLs: e.cfg.STUN}}
	}
	pc, err := e.api.NewPeerConnection(webrtc.Configuration{ICEServers: ice})
	if err != nil {
		conn.Close()
		e.release(port)
		return nil, err
	}
	b := &Bridge{e: e, pc: pc, conn: conn, port: port, opened: time.Now(), dtmfPT: 101, ssrc: randUint32(),
		toLine: restamper{seq: uint16(randUint32()), ts: randUint32()}, toApp: restamper{seq: uint16(randUint32()), ts: randUint32()}}
	pc.OnConnectionStateChange(func(s webrtc.PeerConnectionState) {
		if s != webrtc.PeerConnectionStateClosed {
			e.log.Info("app connection", "state", s.String(), "port", port, "secondsIn", int(time.Since(b.opened).Seconds()))
		}
		// Disconnected can recover (a network switch); Failed is final.
		if s == webrtc.PeerConnectionStateFailed {
			if b.OnFailed != nil {
				go b.OnFailed()
			}
		}
	})
	return b, nil
}

func (e *Engine) listen() (*net.UDPConn, int, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	// RTP ports are even by convention (RTCP would take the odd one above).
	for p := e.cfg.RTPMin &^ 1; p <= e.cfg.RTPMax; p += 2 {
		if e.used[p] {
			continue
		}
		addr := &net.UDPAddr{Port: p}
		if e.cfg.RTPPublicPort > 0 {
			addr.IP = net.IPv4(127, 0, 0, 1) // only the bridge reaches it
		}
		c, err := net.ListenUDP("udp4", addr)
		if err != nil {
			continue
		}
		e.used[p] = true
		return c, p, nil
	}
	return nil, 0, fmt.Errorf("no free RTP port in %d-%d", e.cfg.RTPMin, e.cfg.RTPMax)
}

func (e *Engine) release(port int) {
	e.mu.Lock()
	delete(e.used, port)
	e.mu.Unlock()
}

// AnswerApp takes the app's WebRTC offer and returns our answer, with every
// ICE candidate already in it (no trickle: one round trip over the socket).
func (b *Bridge) AnswerApp(offer string) (string, error) {
	b.offers.Lock()
	defer b.offers.Unlock()
	if err := b.pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: offer}); err != nil {
		return "", fmt.Errorf("app offer: %w", err)
	}
	out, err := webrtc.NewTrackLocalStaticRTP(webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypePCMU, ClockRate: 8000, Channels: 1}, "audio", "sippycup")
	if err != nil {
		return "", err
	}
	sender, err := b.pc.AddTrack(out)
	if err != nil {
		return "", err
	}
	b.out = out
	go func() { // RTCP from the app: read and drop, or the sender stalls.
		buf := make([]byte, 1500)
		for {
			if _, _, err := sender.Read(buf); err != nil {
				return
			}
		}
	}()
	b.pc.OnTrack(func(t *webrtc.TrackRemote, _ *webrtc.RTPReceiver) {
		b.e.log.Debug("app audio track", "codec", t.Codec().MimeType, "ssrc", t.SSRC())
		for {
			p, _, err := t.ReadRTP()
			if err != nil {
				return
			}
			b.fromApp.Add(1)
			b.toVoIPms(p)
		}
	})
	return b.answer()
}

// Reconnect moves the app's leg to a new network path, from a fresh offer
// with an ICE restart: the phone went from Wi-Fi to cell, say. The call, its
// encryption and the VoIP.ms side carry on.
func (b *Bridge) Reconnect(offer string) (string, error) {
	b.offers.Lock()
	defer b.offers.Unlock()
	if b.pc.RemoteDescription() == nil {
		return "", errors.New("the call has no audio connection yet")
	}
	if err := b.pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: offer}); err != nil {
		return "", fmt.Errorf("app offer: %w", err)
	}
	b.e.log.Info("app reconnecting", "port", b.port, "secondsIn", int(time.Since(b.opened).Seconds()))
	return b.answer()
}

// answer answers the offer just set (b.offers held).
func (b *Bridge) answer() (string, error) {
	answer, err := b.pc.CreateAnswer(nil)
	if err != nil {
		return "", err
	}
	gathered := webrtc.GatheringCompletePromise(b.pc)
	if err := b.pc.SetLocalDescription(answer); err != nil {
		return "", err
	}
	select {
	case <-gathered:
	case <-time.After(5 * time.Second): // STUN slow or blocked: go with what we have
	}
	return b.e.announce(b.pc.LocalDescription().SDP), nil
}

// announce gives our host candidate at PublicIP the bridge's port
// (WebRTCPublicPort) in place of the one we listen on. The app's checks then
// come to us through the bridge, from the relay's socket, and ICE answers
// them there (a peer-reflexive pair), so audio goes back the same way.
func (e *Engine) announce(sdp string) string {
	pp := e.cfg.WebRTCPublicPort
	if pp == 0 || e.cfg.PublicIP == "" {
		return sdp
	}
	from := " " + e.cfg.PublicIP + " " + strconv.Itoa(e.WebRTCPort()) + " typ host"
	to := " " + e.cfg.PublicIP + " " + strconv.Itoa(pp) + " typ host"
	return strings.ReplaceAll(sdp, from, to)
}

// SIPDescription is our side of the SIP leg's SDP, at ip (the address
// VoIP.ms knows us by).
func (b *Bridge) SIPDescription(ip string) []byte {
	id := strconv.FormatUint(uint64(randUint32()), 10)
	port := b.port
	if pp := b.e.cfg.RTPPublicPort; pp > 0 {
		ip, port = b.e.cfg.PublicIP, pp+b.port-b.e.cfg.RTPMin
	}
	b.mu.Lock()
	if b.dec == nil {
		b.offered = true // nothing from VoIP.ms yet: this is an offer
	}
	proto, crypto := "RTP/AVP", ""
	if b.srtp {
		proto, crypto = "RTP/SAVP", b.local.Line()
	}
	b.mu.Unlock()
	lines := []string{
		"v=0",
		"o=sippycup " + id + " " + id + " IN IP4 " + ip,
		"s=sippy-cup",
		"c=IN IP4 " + ip,
		"t=0 0",
		"m=audio " + strconv.Itoa(port) + " " + proto + " 0 101",
		"a=rtpmap:0 PCMU/8000",
		"a=rtpmap:101 telephone-event/8000",
		"a=fmtp:101 0-16",
		"a=ptime:20",
		"a=sendrecv",
	}
	if crypto != "" {
		lines = append(lines, crypto)
	}
	return []byte(strings.Join(append(lines, ""), "\r\n"))
}

// SetSIPRemote reads VoIP.ms's SDP: where to send RTP, and that PCMU is on
// offer. It also starts the VoIP.ms → app direction.
func (b *Bridge) SetSIPRemote(sdp []byte) error {
	r, err := ParseSIPDescription(sdp)
	if err != nil {
		return err
	}
	b.mu.Lock()
	if err := b.keys(r); err != nil {
		b.mu.Unlock()
		return err
	}
	// Behind a bridge, VoIP.ms's address is no use to us: audio goes back
	// the way it came in, so we wait to learn that.
	if !b.latched && b.e.cfg.RTPPublicPort == 0 {
		b.remote = r.Addr
	}
	if r.DTMFType != 0 {
		b.dtmfPT = r.DTMFType
	}
	first := b.remote != nil
	b.mu.Unlock()
	if first {
		b.punch()
	}
	return nil
}

// UseSRTP turns on SRTP for the VoIP.ms leg (a line on SIP over TLS). Call
// it before SIPDescription and SetSIPRemote.
func (b *Bridge) UseSRTP() error {
	key, err := newKey()
	if err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.srtp = true
	b.local = Crypto{Tag: 1, Suite: defaultSuite, Key: key}
	return nil
}

// keys takes VoIP.ms's SRTP key from its SDP (b.mu held). Answering an
// offer, we take its first suite we support, under its tag; answering ours,
// it must be our suite and tag.
func (b *Bridge) keys(r *SIPRemote) error {
	if !b.srtp {
		if r.Secure {
			return errors.New("VoIP.ms wants SRTP (Encrypted SIP Traffic is on for this sub account): set the line's SIP transport to tls")
		}
		return nil
	}
	if !r.Secure || len(r.Crypto) == 0 {
		return errNoSRTP
	}
	var pick *Crypto
	for i, c := range r.Crypto {
		if b.offered && (c.Tag != b.local.Tag || c.Suite != b.local.Suite) {
			continue
		}
		if pick == nil || (c.Suite == defaultSuite && pick.Suite != defaultSuite && !b.offered) {
			pick = &r.Crypto[i]
		}
	}
	if pick == nil {
		return errNoSRTP
	}
	if !b.offered && (b.enc == nil || b.local.Suite != pick.Suite) {
		b.local.Tag, b.local.Suite = pick.Tag, pick.Suite
		b.enc = nil
	}
	if b.enc == nil {
		enc, err := context(b.local)
		if err != nil {
			return err
		}
		b.enc = enc
	}
	if b.dec == nil || !bytes.Equal(b.remoteKey, pick.Key) {
		dec, err := context(*pick)
		if err != nil {
			return err
		}
		b.dec, b.remoteKey = dec, pick.Key
	}
	return nil
}

// Start pumps VoIP.ms → app. Call once, after SetSIPRemote.
func (b *Bridge) Start() {
	go func() {
		buf := make([]byte, 1500)
		dbuf := make([]byte, 1500)
		var p rtp.Packet
		for {
			n, from, err := b.conn.ReadFromUDP(buf)
			if err != nil {
				return
			}
			pkt := buf[:n]
			b.mu.Lock()
			secure, dec := b.srtp, b.dec
			b.mu.Unlock()
			if secure {
				// Only audio signed with VoIP.ms's key gets any further: not
				// played, and not trusted as where to send ours.
				if dec == nil {
					continue
				}
				plain, err := dec.DecryptRTP(dbuf[:0], pkt, nil)
				if err != nil {
					b.forged.Add(1)
					continue
				}
				pkt = plain
			}
			if p.Unmarshal(pkt) != nil || p.PayloadType != pcmu {
				continue // comfort noise, DTMF echoes, junk
			}
			b.mu.Lock()
			// Symmetric RTP: answer to wherever it actually comes from, which
			// is right even when the SDP address is behind someone's NAT.
			if !b.latched || !b.remote.IP.Equal(from.IP) || b.remote.Port != from.Port {
				if b.remote == nil || b.remote.IP.Equal(from.IP) || isPrivate(b.remote.IP) || !b.latched {
					b.remote, b.latched = from, true
				}
			}
			b.mu.Unlock()
			b.fromVoIPms.Add(1)
			b.sendApp(&p, true)
		}
	}()
}

// sendApp plays p to the app: VoIP.ms's audio (theirs), or our ringback until
// there's something to hear in that. Early media can be plain silence, which
// mustn't cut the ringing off; an answer stops it either way (StopRingback).
func (b *Bridge) sendApp(p *rtp.Packet, theirs bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if theirs {
		if b.ringing && !audible(p.Payload) {
			return
		}
		b.theirs, b.ringing = true, false
	} else if b.theirs || !b.ringing {
		return
	}
	if b.out == nil {
		return // the app's leg isn't set up yet
	}
	now := time.Now()
	seq, ts, ok := b.toApp.next(&p.Header, now)
	if !ok {
		return
	}
	if b.rec != nil && theirs {
		b.rec.add(fromThem, ts, p.Payload, now)
	}
	q := *p
	q.SequenceNumber, q.Timestamp = seq, ts
	_ = b.out.WriteRTP(&q)
}

// silentAfter is how long an answered call may go without a packet from
// VoIP.ms before that's logged as a silent call.
const silentAfter = 3 * time.Second

// Answered says the call was picked up: the ringback stops, and if no audio
// comes from VoIP.ms soon after, the log says so, with what we sent.
func (b *Bridge) Answered() {
	b.StopRingback()
	b.mu.Lock()
	first := !b.answered
	b.answered = true
	b.mu.Unlock()
	if first {
		time.AfterFunc(silentAfter, b.checkSilent)
	}
}

func (b *Bridge) checkSilent() {
	b.mu.Lock()
	closed, to := b.closed, ""
	if b.remote != nil {
		to = b.remote.String()
	}
	b.mu.Unlock()
	if closed || b.fromVoIPms.Load() > 0 {
		return
	}
	b.e.log.Warn("answered, but no audio from VoIP.ms", "port", b.port, "sendingTo", to, "sentVoIPms", b.sentVoIPms.Load(), "fromApp", b.fromApp.Load(), "forged", b.forged.Load())
}

// punch sends a few frames of silence so NATs on the way open up for the
// return audio before the app's first packet arrives.
func (b *Bridge) punch() {
	go func() {
		for i := 0; i < 5; i++ {
			b.sendSilence()
			time.Sleep(20 * time.Millisecond)
		}
	}()
}

var silence = func() (s [frame]byte) {
	for i := range s {
		s[i] = ulawSilence
	}
	return
}()

func (b *Bridge) toVoIPms(p *rtp.Packet) {
	b.mu.Lock()
	now := time.Now()
	seq, ts, ok := b.toLine.next(&p.Header, now)
	if ok && b.rec != nil {
		b.rec.add(fromUs, ts, p.Payload, now)
	}
	b.mu.Unlock()
	if ok {
		b.sendFrame(seq, ts, p.Payload, p.Marker)
	}
}

// sendSilence sends a frame of silence, until the app's audio has started.
func (b *Bridge) sendSilence() {
	b.mu.Lock()
	if b.toLine.started {
		b.mu.Unlock()
		return
	}
	seq := b.toLine.splice()
	b.toLine.ts += frame
	b.toLine.at = time.Now()
	ts := b.toLine.ts
	b.mu.Unlock()
	b.sendFrame(seq, ts, silence[:], false)
}

func (b *Bridge) sendFrame(seq uint16, ts uint32, payload []byte, marker bool) {
	b.mu.Lock()
	if b.closed || b.remote == nil {
		b.mu.Unlock()
		return
	}
	p := rtp.Packet{Header: rtp.Header{Version: 2, PayloadType: pcmu, SequenceNumber: seq, Timestamp: ts, SSRC: b.ssrc, Marker: marker}, Payload: payload}
	raw, to := b.seal(&p)
	b.mu.Unlock()
	if raw != nil {
		if _, err := b.conn.WriteToUDP(raw, to); err == nil {
			b.sentVoIPms.Add(1)
		}
	}
}

// seal is p as it goes on the wire, encrypted with our SRTP key when that's
// on, and where to (b.mu held). nil: nothing to send yet (no SRTP keys).
func (b *Bridge) seal(p *rtp.Packet) ([]byte, *net.UDPAddr) {
	raw, err := p.Marshal()
	if err != nil {
		return nil, nil
	}
	if b.srtp {
		if b.enc == nil {
			return nil, nil
		}
		if raw, err = b.enc.EncryptRTP(nil, raw, nil); err != nil {
			return nil, nil
		}
	}
	return raw, b.remote
}

// SendDTMF sends one key as RFC 4733 telephone-events (about 100 ms).
func (b *Bridge) SendDTMF(key string) error {
	code := strings.Index("0123456789*#ABCD", strings.ToUpper(key))
	if len(key) != 1 || code < 0 {
		return errors.New("not a DTMF key")
	}
	go func() {
		b.mu.Lock()
		ts := b.toLine.ts
		pt := b.dtmfPT
		b.mu.Unlock()
		send := func(dur uint16, end, marker bool) {
			payload := []byte{byte(code), 10, 0, 0} // volume -10 dBm0
			if end {
				payload[1] |= 0x80
			}
			binary.BigEndian.PutUint16(payload[2:], dur)
			b.mu.Lock()
			if b.closed || b.remote == nil {
				b.mu.Unlock()
				return
			}
			p := rtp.Packet{Header: rtp.Header{Version: 2, PayloadType: pt, SequenceNumber: b.toLine.splice(), Timestamp: ts, SSRC: b.ssrc, Marker: marker}, Payload: payload}
			raw, to := b.seal(&p)
			b.mu.Unlock()
			if raw != nil {
				_, _ = b.conn.WriteToUDP(raw, to)
			}
		}
		for i := 1; i <= 5; i++ {
			send(uint16(i*frame), false, i == 1)
			time.Sleep(20 * time.Millisecond)
		}
		for i := 0; i < 3; i++ { // the end packet, sent three times per RFC 4733
			send(6*frame, true, false)
		}
	}()
	return nil
}

func (b *Bridge) Close() {
	b.StopRingback()
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return
	}
	b.closed = true
	in, app := b.toApp, b.toLine
	b.mu.Unlock()
	b.e.log.Info("call audio", "srtp", b.srtp, "fromVoIPms", b.fromVoIPms.Load(), "fromApp", b.fromApp.Load(), "sentVoIPms", b.sentVoIPms.Load(), "forged", b.forged.Load(),
		"lostFromVoIPms", in.lost, "lateFromVoIPms", in.late, "lostFromApp", app.lost, "lateFromApp", app.late)
	_ = b.pc.Close()
	_ = b.conn.Close()
	b.e.release(b.port)
}

// SIPRemote is what we need from VoIP.ms's SDP.
type SIPRemote struct {
	Addr     *net.UDPAddr
	DTMFType uint8
	// Secure: the audio is RTP/SAVP (SRTP), keyed by Crypto (the suites we
	// take, in SDP order).
	Secure bool
	Crypto []Crypto
}

// ParseSIPDescription reads the audio address and payload types from an SDP
// offer or answer, and fails if PCMU isn't one of them.
func ParseSIPDescription(sdp []byte) (*SIPRemote, error) {
	var sessionIP, mediaIP string
	port := 0
	inAudio := false
	hasPCMU := false
	r := &SIPRemote{}
	for _, line := range strings.Split(strings.ReplaceAll(string(sdp), "\r\n", "\n"), "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "m="):
			f := strings.Fields(line[2:])
			inAudio = len(f) >= 4 && f[0] == "audio" && port == 0
			if inAudio {
				port, _ = strconv.Atoi(f[1])
				r.Secure = f[2] == "RTP/SAVP"
				for _, pt := range f[3:] {
					if pt == "0" {
						hasPCMU = true
					}
				}
			}
		case strings.HasPrefix(line, "c="):
			f := strings.Fields(line[2:])
			if len(f) == 3 {
				if inAudio {
					mediaIP = f[2]
				} else if port == 0 {
					sessionIP = f[2]
				}
			}
		case inAudio && strings.HasPrefix(line, "a=crypto:"):
			if c, ok := parseCrypto(line); ok {
				r.Crypto = append(r.Crypto, c)
			}
		case inAudio && strings.HasPrefix(line, "a=rtpmap:"):
			f := strings.Fields(line[len("a=rtpmap:"):])
			if len(f) == 2 && strings.HasPrefix(strings.ToLower(f[1]), "telephone-event/8000") {
				if pt, err := strconv.Atoi(f[0]); err == nil && pt >= 96 && pt <= 127 {
					r.DTMFType = uint8(pt)
				}
			}
		}
	}
	ip := mediaIP
	if ip == "" {
		ip = sessionIP
	}
	if port == 0 || ip == "" {
		return nil, errors.New("no audio in the SDP")
	}
	if !hasPCMU {
		return nil, errors.New("VoIP.ms didn't offer PCMU (G.711u): check the sub account's codecs")
	}
	parsed := net.ParseIP(ip)
	if parsed == nil {
		return nil, fmt.Errorf("SDP address %q isn't an IP", ip)
	}
	r.Addr = &net.UDPAddr{IP: parsed, Port: port}
	return r, nil
}

func isPrivate(ip net.IP) bool { return ip.IsPrivate() || ip.IsLoopback() || ip.IsUnspecified() }

func randUint32() uint32 {
	var b [4]byte
	_, _ = rand.Read(b[:])
	return binary.BigEndian.Uint32(b[:])
}
