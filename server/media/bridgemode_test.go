package media

import (
	"bytes"
	"io"
	"log/slog"
	"net"
	"strconv"
	"testing"
	"time"

	"github.com/pion/rtp"
)

// Behind a Super Matrix port-range bridge: our SDP gives the bridge's
// address and port, our socket is on loopback only, we never send first,
// and we answer whoever reaches us (the relay's socket for VoIP.ms).
func TestBehindPortRangeBridge(t *testing.T) {
	const public, publicPort = "203.0.113.9", 30000
	e, err := NewEngine(Config{RTPMin: 21600, RTPMax: 21700, PublicIP: public, RTPPublicPort: publicPort},
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	b, err := e.NewBridge()
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	if ip := b.conn.LocalAddr().(*net.UDPAddr).IP; !ip.IsLoopback() {
		t.Fatalf("RTP socket on %v, want loopback only", ip)
	}
	sdp := b.SIPDescription("192.0.2.50")
	wantPort := publicPort + b.port - 21600
	if !bytes.Contains(sdp, []byte("c=IN IP4 "+public)) || !bytes.Contains(sdp, []byte("m=audio "+strconv.Itoa(wantPort)+" ")) {
		t.Fatalf("SDP should give %s:%d:\n%s", public, wantPort, sdp)
	}

	// VoIP.ms's real address: it must never hear from us directly.
	direct, _ := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	defer direct.Close()
	remote := "v=0\r\nc=IN IP4 127.0.0.1\r\nm=audio " + strconv.Itoa(direct.LocalAddr().(*net.UDPAddr).Port) + " RTP/AVP 0\r\n"
	if err := b.SetSIPRemote([]byte(remote)); err != nil {
		t.Fatal(err)
	}
	b.Start()
	b.sendFrame(silence[:], false)
	_ = direct.SetReadDeadline(time.Now().Add(300 * time.Millisecond))
	if _, _, err := direct.ReadFromUDP(make([]byte, 1500)); err == nil {
		t.Fatal("sent to VoIP.ms directly, around the bridge")
	}

	// The relay delivers VoIP.ms's audio; our audio goes back to the relay.
	relay, _ := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	defer relay.Close()
	p := rtp.Packet{Header: rtp.Header{Version: 2, PayloadType: 0, SequenceNumber: 1, SSRC: 5}, Payload: bytes.Repeat([]byte{0x42}, 160)}
	raw, _ := p.Marshal()
	_, _ = relay.WriteToUDP(raw, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: b.port})
	deadline := time.Now().Add(2 * time.Second)
	for b.fromVoIPms.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	b.sendFrame(silence[:], false)
	_ = relay.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, _, err := relay.ReadFromUDP(make([]byte, 1500)); err != nil {
		t.Fatal("our audio didn't go back through the bridge")
	}
}
