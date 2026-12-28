package media

import (
	"bytes"
	"io"
	"log/slog"
	"net"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/pion/rtp"
	"github.com/pion/webrtc/v4"
)

func TestParseSIPDescription(t *testing.T) {
	sdp := "v=0\r\no=- 1 1 IN IP4 208.100.60.10\r\ns=-\r\nc=IN IP4 208.100.60.10\r\nt=0 0\r\n" +
		"m=audio 13456 RTP/AVP 0 8 101\r\na=rtpmap:0 PCMU/8000\r\na=rtpmap:101 telephone-event/8000\r\n"
	r, err := ParseSIPDescription([]byte(sdp))
	if err != nil {
		t.Fatal(err)
	}
	if r.Addr.String() != "208.100.60.10:13456" || r.DTMFType != 101 {
		t.Fatalf("got %v %d", r.Addr, r.DTMFType)
	}
	if _, err := ParseSIPDescription([]byte("v=0\r\nc=IN IP4 1.2.3.4\r\nm=audio 4000 RTP/AVP 18\r\n")); err == nil {
		t.Fatal("accepted an SDP without PCMU")
	}
}

// TestBridge joins a real WebRTC peer (the app) to a UDP socket (VoIP.ms)
// and checks audio goes both ways, untouched, plus a DTMF key.
func TestBridge(t *testing.T) {
	e, err := NewEngine(Config{RTPMin: 21000, RTPMax: 21100}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	b, err := e.NewBridge()
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()

	// The app: a browser-like peer with a PCMU mic track.
	m := &webrtc.MediaEngine{}
	if err := m.RegisterDefaultCodecs(); err != nil {
		t.Fatal(err)
	}
	app, err := webrtc.NewAPI(webrtc.WithMediaEngine(m)).NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	mic, _ := webrtc.NewTrackLocalStaticRTP(webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypePCMU, ClockRate: 8000, Channels: 1}, "mic", "app")
	if _, err := app.AddTrack(mic); err != nil {
		t.Fatal(err)
	}
	heard := make(chan []byte, 100)
	app.OnTrack(func(tr *webrtc.TrackRemote, _ *webrtc.RTPReceiver) {
		for {
			p, _, err := tr.ReadRTP()
			if err != nil {
				return
			}
			heard <- p.Payload
		}
	})
	offer, _ := app.CreateOffer(nil)
	gathered := webrtc.GatheringCompletePromise(app)
	_ = app.SetLocalDescription(offer)
	<-gathered
	answer, err := b.AnswerApp(app.LocalDescription().SDP)
	if err != nil {
		t.Fatal(err)
	}
	if err := app.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: answer}); err != nil {
		t.Fatal(err)
	}

	// VoIP.ms: a UDP socket that sends and receives RTP.
	voip, _ := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	defer voip.Close()
	port := voip.LocalAddr().(*net.UDPAddr).Port
	remoteSDP := "v=0\r\nc=IN IP4 127.0.0.1\r\nm=audio " + itoa(port) + " RTP/AVP 0 101\r\na=rtpmap:101 telephone-event/8000\r\n"
	if err := b.SetSIPRemote([]byte(remoteSDP)); err != nil {
		t.Fatal(err)
	}
	b.Start()
	ourSDP := string(b.SIPDescription("127.0.0.1"))
	ourPort := b.port
	if !bytes.Contains([]byte(ourSDP), []byte("m=audio "+itoa(ourPort)+" RTP/AVP 0 101")) {
		t.Fatalf("our SDP: %s", ourSDP)
	}

	connected := make(chan struct{})
	app.OnConnectionStateChange(func(s webrtc.PeerConnectionState) {
		if s == webrtc.PeerConnectionStateConnected {
			close(connected)
		}
	})
	select {
	case <-connected:
	case <-time.After(10 * time.Second):
		t.Fatal("WebRTC didn't connect")
	}

	// VoIP.ms → app.
	toUs := &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: ourPort}
	caller := bytes.Repeat([]byte{0x42}, 160)
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		for seq := uint16(1); ; seq++ {
			select {
			case <-stop:
				return
			case <-time.After(20 * time.Millisecond):
			}
			p := rtp.Packet{Header: rtp.Header{Version: 2, PayloadType: 0, SequenceNumber: seq, Timestamp: uint32(seq) * 160, SSRC: 7}, Payload: caller}
			raw, _ := p.Marshal()
			_, _ = voip.WriteToUDP(raw, toUs)
		}
	}()
	select {
	case got := <-heard:
		if !bytes.Equal(got, caller) {
			t.Fatalf("app heard %x", got[:8])
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the app heard nothing from VoIP.ms")
	}

	// app → VoIP.ms.
	spoken := bytes.Repeat([]byte{0x24}, 160)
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
			t.Fatal("VoIP.ms heard nothing from the app")
		}
		if p.Unmarshal(buf[:n]) == nil && bytes.Equal(p.Payload, spoken) {
			break
		}
	}

	// With both talking, a recording has both.
	path := filepath.Join(t.TempDir(), "call.wav")
	rec, err := b.Record(path)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(600 * time.Millisecond)
	if _, err := rec.Stop(); err != nil {
		t.Fatal(err)
	}
	both, mixed := ulawToLinear[0x42]+ulawToLinear[0x24], 0
	wav := readWAV(t, path)
	for _, v := range wav {
		if v == both {
			mixed++
		}
	}
	if mixed < len(wav)/2 {
		t.Fatalf("both sides are in %d of %d samples", mixed, len(wav))
	}

	// A DTMF key goes out as telephone-event packets.
	if err := b.SendDTMF("5"); err != nil {
		t.Fatal(err)
	}
	for {
		n, _, err := voip.ReadFromUDP(buf)
		if err != nil {
			t.Fatal("no DTMF")
		}
		if p.Unmarshal(buf[:n]) == nil && p.PayloadType == 101 {
			if p.Payload[0] != 5 {
				t.Fatalf("DTMF event %d", p.Payload[0])
			}
			break
		}
	}
}

func itoa(n int) string { return strconv.Itoa(n) }
