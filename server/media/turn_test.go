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
	"github.com/pion/turn/v5"
	"github.com/pion/webrtc/v4"

	"main/media/turnserver"
)

// An app that can only use our TURN relay (as on a network that blocks UDP)
// still gets the call's audio to the server, with the server announcing a
// public IP it doesn't have locally: the setup behind Super Matrix, where the
// relay reaches our audio port on loopback.
func TestBridgeThroughOurTURN(t *testing.T) { throughTURN(t, 0) }

// The same with sippy on Super Matrix's own box: the bridge owns the public
// port (here 9, where nothing listens), so we listen elsewhere, announce
// the bridge's port, and the relay maps it back to ours.
func TestBridgeThroughOurTURNBehindSameBoxBridge(t *testing.T) { throughTURN(t, 9) }

func throughTURN(t *testing.T, publicPort int) {
	const public, secret = "203.0.113.7", "turn-secret-for-tests"
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	turnAddr := l.Addr().String()
	l.Close()
	e, err := NewEngine(Config{RTPMin: 21200, RTPMax: 21300, PublicIP: public, WebRTCPublicPort: publicPort}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	ts, err := turnserver.Start(turnserver.Config{TCPAddr: turnAddr, PublicIP: public, LocalIP: "127.0.0.1", Secret: secret,
		PublicPort: publicPort, LocalPort: e.WebRTCPort()})
	if err != nil {
		t.Fatal(err)
	}
	defer ts.Close()
	announced := e.WebRTCPort()
	if publicPort != 0 {
		announced = publicPort
	}
	b, err := e.NewBridge()
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()

	// The app, relay only, with a login like /v1/rtc gives.
	user, pass, err := turn.GenerateLongTermTURNRESTCredentials(secret, "opaque", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	m := &webrtc.MediaEngine{}
	if err := m.RegisterDefaultCodecs(); err != nil {
		t.Fatal(err)
	}
	app, err := webrtc.NewAPI(webrtc.WithMediaEngine(m)).NewPeerConnection(webrtc.Configuration{
		ICEServers:         []webrtc.ICEServer{{URLs: []string{"turn:" + turnAddr + "?transport=tcp"}, Username: user, Credential: pass}},
		ICETransportPolicy: webrtc.ICETransportPolicyRelay,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	mic, _ := webrtc.NewTrackLocalStaticRTP(webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypePCMU, ClockRate: 8000, Channels: 1}, "mic", "app")
	if _, err := app.AddTrack(mic); err != nil {
		t.Fatal(err)
	}
	offer, _ := app.CreateOffer(nil)
	gathered := webrtc.GatheringCompletePromise(app)
	_ = app.SetLocalDescription(offer)
	<-gathered
	if !bytes.Contains([]byte(app.LocalDescription().SDP), []byte("typ relay")) {
		t.Fatalf("the app got no relay candidate:\n%s", app.LocalDescription().SDP)
	}
	answer, err := b.AnswerApp(app.LocalDescription().SDP)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains([]byte(answer), []byte(public+" "+strconv.Itoa(announced)+" typ host")) {
		t.Fatalf("the server didn't offer %s:%d:\n%s", public, announced, answer)
	}
	connected := make(chan struct{})
	app.OnConnectionStateChange(func(s webrtc.PeerConnectionState) {
		if s == webrtc.PeerConnectionStateConnected {
			close(connected)
		}
	})
	if err := app.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: answer}); err != nil {
		t.Fatal(err)
	}

	voip, _ := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	defer voip.Close()
	sdp := "v=0\r\nc=IN IP4 127.0.0.1\r\nm=audio " + strconv.Itoa(voip.LocalAddr().(*net.UDPAddr).Port) + " RTP/AVP 0\r\n"
	if err := b.SetSIPRemote([]byte(sdp)); err != nil {
		t.Fatal(err)
	}
	b.Start()

	select {
	case <-connected:
	case <-time.After(10 * time.Second):
		t.Fatal("didn't connect through the relay")
	}
	spoken := bytes.Repeat([]byte{0x24}, 160)
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		for seq := uint16(1); ; seq++ {
			select {
			case <-stop:
				return
			case <-time.After(20 * time.Millisecond):
			}
			_ = mic.WriteRTP(&rtp.Packet{Header: rtp.Header{Version: 2, PayloadType: 0, SequenceNumber: seq, Timestamp: uint32(seq) * 160, SSRC: 9}, Payload: spoken})
		}
	}()
	buf := make([]byte, 1500)
	_ = voip.SetReadDeadline(time.Now().Add(5 * time.Second))
	var p rtp.Packet
	for {
		n, _, err := voip.ReadFromUDP(buf)
		if err != nil {
			t.Fatal("VoIP.ms heard nothing from the app through the relay")
		}
		if p.Unmarshal(buf[:n]) == nil && bytes.Equal(p.Payload, spoken) {
			return
		}
	}
}
