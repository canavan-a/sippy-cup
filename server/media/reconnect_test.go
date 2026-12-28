package media

import (
	"bytes"
	"io"
	"log/slog"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pion/ice/v4"
	"github.com/pion/rtp"
	"github.com/pion/webrtc/v4"
)

// lossy is the app's network: a UDP socket that can go dead, as Wi-Fi does
// when you walk out of range.
type lossy struct {
	net.PacketConn
	dead atomic.Bool
}

func (l *lossy) WriteTo(p []byte, a net.Addr) (int, error) {
	if l.dead.Load() {
		return len(p), nil
	}
	return l.PacketConn.WriteTo(p, a)
}

func (l *lossy) ReadFrom(p []byte) (int, net.Addr, error) {
	for {
		n, a, err := l.PacketConn.ReadFrom(p)
		if err != nil || !l.dead.Load() {
			return n, a, err
		}
	}
}

// The app's path dies mid-call and it reconnects: audio flows both ways
// again on the same call, more than once.
func TestReconnect(t *testing.T) {
	e, err := NewEngine(Config{RTPMin: 21900, RTPMax: 21990, IncludeLoopback: true}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	b, err := e.NewBridge()
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	if _, err := b.Reconnect("v=0"); err == nil {
		t.Fatal("reconnected a call that never connected")
	}

	sock, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	wifi := &lossy{PacketConn: sock}
	m := &webrtc.MediaEngine{}
	if err := m.RegisterDefaultCodecs(); err != nil {
		t.Fatal(err)
	}
	se := webrtc.SettingEngine{}
	se.SetICEUDPMux(ice.NewUDPMuxDefault(ice.UDPMuxParams{UDPConn: wifi}))
	se.SetIncludeLoopbackCandidate(true)
	se.SetNetworkTypes([]webrtc.NetworkType{webrtc.NetworkTypeUDP4})
	app, err := webrtc.NewAPI(webrtc.WithMediaEngine(m), webrtc.WithSettingEngine(se)).NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	mic, _ := webrtc.NewTrackLocalStaticRTP(webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypePCMU, ClockRate: 8000, Channels: 1}, "mic", "app")
	if _, err := app.AddTrack(mic); err != nil {
		t.Fatal(err)
	}
	var heard atomic.Int64
	app.OnTrack(func(tr *webrtc.TrackRemote, _ *webrtc.RTPReceiver) {
		for {
			if _, _, err := tr.ReadRTP(); err != nil {
				return
			}
			heard.Add(1)
		}
	})
	negotiate := func(restart bool, answer func(string) (string, error)) {
		t.Helper()
		offer, err := app.CreateOffer(&webrtc.OfferOptions{ICERestart: restart})
		if err != nil {
			t.Fatal(err)
		}
		gathered := webrtc.GatheringCompletePromise(app)
		if err := app.SetLocalDescription(offer); err != nil {
			t.Fatal(err)
		}
		<-gathered
		sdp, err := answer(app.LocalDescription().SDP)
		if err != nil {
			t.Fatal(err)
		}
		if err := app.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: sdp}); err != nil {
			t.Fatal(err)
		}
	}
	negotiate(false, b.AnswerApp)

	// Both ends talk throughout.
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		payload := bytes.Repeat([]byte{0x42}, frame)
		for seq := uint16(1); ; seq++ {
			select {
			case <-stop:
				return
			case <-time.After(20 * time.Millisecond):
			}
			h := rtp.Header{Version: 2, SequenceNumber: seq, Timestamp: uint32(seq) * frame, SSRC: 7}
			_ = mic.WriteRTP(&rtp.Packet{Header: h, Payload: payload})
			b.sendApp(&rtp.Packet{Header: h, Payload: payload}, true)
		}
	}()
	flowing := func(when string) {
		t.Helper()
		in, out := b.fromApp.Load(), heard.Load()
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			if b.fromApp.Load() > in+20 && heard.Load() > out+20 {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatalf("%s: %d packets from the app, %d to it", when, b.fromApp.Load()-in, heard.Load()-out)
	}
	flowing("at the start")
	for _, when := range []string{"after the first reconnect", "after the second"} {
		wifi.dead.Store(true)
		time.Sleep(300 * time.Millisecond)
		in := b.fromApp.Load()
		time.Sleep(200 * time.Millisecond)
		if b.fromApp.Load() != in {
			t.Fatal("the dead network still carries audio")
		}
		wifi.dead.Store(false)
		start := time.Now()
		negotiate(true, b.Reconnect)
		flowing(when)
		t.Logf("%s: audio back in %v", when, time.Since(start))
	}
}
