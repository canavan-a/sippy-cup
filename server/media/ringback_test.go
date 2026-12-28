package media

import (
	"bytes"
	"io"
	"log/slog"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pion/rtp"
	"github.com/pion/webrtc/v4"
)

func TestULaw(t *testing.T) {
	for in, want := range map[int16]byte{0: 0xFF, 32767: 0x80, -32768: 0x00, 1000: 0xCE, -1000: 0x4E} {
		if got := linearToULaw(in); got != want {
			t.Errorf("µ-law(%d) = %#x, want %#x", in, got, want)
		}
	}
}

// A call ringing with no early media: the app hears our ringback until
// VoIP.ms's own audio starts, and then only that.
func TestRingbackUntilTheirAudio(t *testing.T) {
	e, err := NewEngine(Config{RTPMin: 21400, RTPMax: 21500}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	b, err := e.NewBridge()
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()

	m := &webrtc.MediaEngine{}
	if err := m.RegisterDefaultCodecs(); err != nil {
		t.Fatal(err)
	}
	app, err := webrtc.NewAPI(webrtc.WithMediaEngine(m)).NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	if _, err := app.AddTransceiverFromKind(webrtc.RTPCodecTypeAudio, webrtc.RTPTransceiverInit{Direction: webrtc.RTPTransceiverDirectionRecvonly}); err != nil {
		t.Fatal(err)
	}
	heard := make(chan []byte, 1000)
	app.OnTrack(func(tr *webrtc.TrackRemote, _ *webrtc.RTPReceiver) {
		for {
			p, _, err := tr.ReadRTP()
			if err != nil {
				return
			}
			heard <- append([]byte(nil), p.Payload...)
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

	b.Ringback() // a 180
	b.Ringback() // a second 180 doesn't start another
	wait := func(what string, ok func([]byte) bool) {
		t.Helper()
		deadline := time.After(10 * time.Second)
		for {
			select {
			case p := <-heard:
				if ok(p) {
					return
				}
			case <-deadline:
				t.Fatal("never heard " + what)
			}
		}
	}
	wait("the ringback", isRingTone)

	// Early media from VoIP.ms: it takes over.
	voip, _ := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	defer voip.Close()
	sdp := "v=0\r\nc=IN IP4 127.0.0.1\r\nm=audio " + itoa(voip.LocalAddr().(*net.UDPAddr).Port) + " RTP/AVP 0\r\n"
	if err := b.SetSIPRemote([]byte(sdp)); err != nil {
		t.Fatal(err)
	}
	b.Start()
	theirs := bytes.Repeat([]byte{0x42}, 160)
	var talking atomic.Bool // until then their early media is silence
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		for seq := uint16(1); ; seq++ {
			select {
			case <-stop:
				return
			case <-time.After(20 * time.Millisecond):
			}
			payload := silence[:]
			if talking.Load() {
				payload = theirs
			}
			p := rtp.Packet{Header: rtp.Header{Version: 2, PayloadType: 0, SequenceNumber: seq, Timestamp: uint32(seq) * 160, SSRC: 7}, Payload: payload}
			raw, _ := p.Marshal()
			_, _ = voip.WriteToUDP(raw, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: b.port})
		}
	}()
	time.Sleep(200 * time.Millisecond)
	if b.fromVoIPms.Load() == 0 {
		t.Fatal("their silence never arrived")
	}
	for len(heard) > 0 {
		<-heard
	}
	wait("the ringback over their silence", isRingTone)
	talking.Store(true)
	wait("their audio", func(p []byte) bool { return bytes.Equal(p, theirs) })
	time.Sleep(100 * time.Millisecond) // anything already in flight
	for len(heard) > 0 {
		<-heard
	}
	time.Sleep(300 * time.Millisecond)
	for len(heard) > 0 {
		if p := <-heard; isRingTone(p) {
			t.Fatal("still ringing after their audio started")
		}
	}
}

func isRingTone(p []byte) bool {
	for i := range ringTone {
		if bytes.Equal(p, ringTone[i][:]) {
			return true
		}
	}
	return false
}

// Once they answer, their audio goes through even when it's silence.
func TestAnswerEndsRingback(t *testing.T) {
	b := &Bridge{ringStop: make(chan struct{}), ringing: true}
	quiet := &rtp.Packet{Payload: silence[:]}
	b.sendApp(quiet, true)
	if b.theirs {
		t.Fatal("silence took over from the ringback")
	}
	b.StopRingback()
	b.sendApp(quiet, true)
	if !b.theirs {
		t.Fatal("their audio was held back after the answer")
	}
}
