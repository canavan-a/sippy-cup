package media

import (
	"bytes"
	"io"
	"log/slog"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/pion/rtp"
	"github.com/pion/srtp/v3"
)

func srtpEngine(t *testing.T) *Engine {
	t.Helper()
	e, err := NewEngine(Config{RTPMin: 21400, RTPMax: 21500}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { e.Close() })
	return e
}

// ourCrypto is the a=crypto line in our SDP.
func ourCrypto(t *testing.T, sdp []byte) Crypto {
	t.Helper()
	for _, l := range strings.Split(string(sdp), "\r\n") {
		if strings.HasPrefix(l, "a=crypto:") {
			c, ok := parseCrypto(l)
			if !ok {
				t.Fatalf("bad crypto line %q", l)
			}
			return c
		}
	}
	t.Fatalf("no a=crypto in our SDP:\n%s", sdp)
	return Crypto{}
}

// VoIP.ms offers SRTP (two suites, as Asterisk does); we answer with its
// tag, encrypt what we send, and take only audio that authenticates.
func TestSRTPAnswer(t *testing.T) {
	e := srtpEngine(t)
	b, err := e.NewBridge()
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	if err := b.UseSRTP(); err != nil {
		t.Fatal(err)
	}

	voip, _ := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	defer voip.Close()
	theirKey, _ := newKey()
	theirs := Crypto{Tag: 2, Suite: "AES_CM_128_HMAC_SHA1_80", Key: theirKey}
	other := Crypto{Tag: 1, Suite: "AES_CM_128_HMAC_SHA1_32", Key: theirKey}
	offer := "v=0\r\nc=IN IP4 127.0.0.1\r\nm=audio " + strconv.Itoa(voip.LocalAddr().(*net.UDPAddr).Port) +
		" RTP/SAVP 0 101\r\na=rtpmap:101 telephone-event/8000\r\n" + other.Line() + "\r\n" + theirs.Line() + "\r\n"
	if err := b.SetSIPRemote([]byte(offer)); err != nil {
		t.Fatal(err)
	}
	answer := b.SIPDescription("127.0.0.1")
	if !bytes.Contains(answer, []byte(" RTP/SAVP 0 101")) {
		t.Fatalf("answer isn't SRTP:\n%s", answer)
	}
	ours := ourCrypto(t, answer)
	if ours.Tag != 2 || ours.Suite != "AES_CM_128_HMAC_SHA1_80" || bytes.Equal(ours.Key, theirKey) {
		t.Fatalf("answered %+v", ours)
	}
	b.Start()

	// What we send (the punch silence) is SRTP under our key, not plain RTP.
	dec, _ := srtp.CreateContext(ours.Key[:16], ours.Key[16:], srtp.ProtectionProfileAes128CmHmacSha1_80)
	buf := make([]byte, 1500)
	_ = voip.SetReadDeadline(time.Now().Add(3 * time.Second))
	n, from, err := voip.ReadFromUDP(buf)
	if err != nil {
		t.Fatal("nothing sent")
	}
	var plain rtp.Packet
	if p := (rtp.Packet{}); p.Unmarshal(buf[:n]) == nil && bytes.Equal(p.Payload, silence[:]) {
		t.Fatal("sent plain RTP")
	}
	out, err := dec.DecryptRTP(nil, buf[:n], nil)
	if err != nil || plain.Unmarshal(out) != nil || !bytes.Equal(plain.Payload, silence[:]) {
		t.Fatalf("our packet didn't decrypt to silence: %v", err)
	}

	// Plain RTP, and SRTP under the wrong key, are dropped.
	pkt := func(seq uint16) []byte {
		p := rtp.Packet{Header: rtp.Header{Version: 2, PayloadType: 0, SequenceNumber: seq, Timestamp: uint32(seq) * 160, SSRC: 77}, Payload: bytes.Repeat([]byte{0x42}, 160)}
		raw, _ := p.Marshal()
		return raw
	}
	_, _ = voip.WriteToUDP(pkt(1), from)
	wrongKey, _ := newKey()
	wrong, _ := srtp.CreateContext(wrongKey[:16], wrongKey[16:], srtp.ProtectionProfileAes128CmHmacSha1_80)
	forged, _ := wrong.EncryptRTP(nil, pkt(2), nil)
	_, _ = voip.WriteToUDP(forged, from)
	// Real audio from VoIP.ms gets through, once: the replay is dropped.
	enc, _ := srtp.CreateContext(theirKey[:16], theirKey[16:], srtp.ProtectionProfileAes128CmHmacSha1_80)
	good, _ := enc.EncryptRTP(nil, pkt(3), nil)
	_, _ = voip.WriteToUDP(good, from)
	_, _ = voip.WriteToUDP(good, from)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && (b.fromVoIPms.Load() < 1 || b.forged.Load() < 3) {
		time.Sleep(10 * time.Millisecond)
	}
	if got, bad := b.fromVoIPms.Load(), b.forged.Load(); got != 1 || bad != 3 {
		t.Fatalf("accepted %d, dropped %d; want 1 and 3 (plain, wrong key, replay)", got, bad)
	}
}

// Calling out: we offer SRTP with tag 1, and VoIP.ms's answer must match it.
func TestSRTPOffer(t *testing.T) {
	e := srtpEngine(t)
	b, _ := e.NewBridge()
	defer b.Close()
	_ = b.UseSRTP()
	offer := b.SIPDescription("127.0.0.1")
	ours := ourCrypto(t, offer)
	if ours.Tag != 1 || ours.Suite != defaultSuite {
		t.Fatalf("offered %+v", ours)
	}
	key, _ := newKey()
	wrongTag := Crypto{Tag: 5, Suite: defaultSuite, Key: key}
	sdp := func(c Crypto) []byte {
		return []byte("v=0\r\nc=IN IP4 127.0.0.1\r\nm=audio 4000 RTP/SAVP 0\r\n" + c.Line() + "\r\n")
	}
	if err := b.SetSIPRemote(sdp(wrongTag)); err == nil {
		t.Fatal("took an answer under another tag")
	}
	if err := b.SetSIPRemote(sdp(Crypto{Tag: 1, Suite: defaultSuite, Key: key})); err != nil {
		t.Fatal(err)
	}
}

// A line and VoIP.ms that disagree about encryption say so.
func TestSRTPMismatch(t *testing.T) {
	e := srtpEngine(t)
	plain, _ := e.NewBridge()
	defer plain.Close()
	key, _ := newKey()
	savp := "v=0\r\nc=IN IP4 127.0.0.1\r\nm=audio 4000 RTP/SAVP 0\r\n" + Crypto{Tag: 1, Suite: defaultSuite, Key: key}.Line() + "\r\n"
	if err := plain.SetSIPRemote([]byte(savp)); err == nil || !strings.Contains(err.Error(), "tls") {
		t.Fatalf("plain line, SRTP offer: %v", err)
	}
	secure, _ := e.NewBridge()
	defer secure.Close()
	_ = secure.UseSRTP()
	if err := secure.SetSIPRemote([]byte("v=0\r\nc=IN IP4 127.0.0.1\r\nm=audio 4000 RTP/AVP 0\r\n")); err != errNoSRTP {
		t.Fatalf("SRTP line, plain offer: %v", err)
	}
}
