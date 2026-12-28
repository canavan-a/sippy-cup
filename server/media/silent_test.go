package media

import (
	"bytes"
	"log/slog"
	"net"
	"strings"
	"testing"
	"time"
)

// Without a bridge in the way, VoIP.ms hears from us before it has sent
// anything, and an answered call that stays silent is logged.
func TestSendsFirstAndLogsSilence(t *testing.T) {
	var log bytes.Buffer
	e, err := NewEngine(Config{RTPMin: 21800, RTPMax: 21900}, slog.New(slog.NewTextHandler(&log, nil)))
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	b, err := e.NewBridge()
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	voip, _ := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	defer voip.Close()
	addr := voip.LocalAddr().(*net.UDPAddr)
	if err := b.SetSIPRemote([]byte("v=0\r\nc=IN IP4 127.0.0.1\r\nm=audio " + itoa(addr.Port) + " RTP/AVP 0\r\n")); err != nil {
		t.Fatal(err)
	}
	b.Start()
	_ = voip.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, _, err := voip.ReadFromUDP(make([]byte, 1500)); err != nil {
		t.Fatal("we waited for VoIP.ms to send first")
	}

	b.checkSilent()
	if s := log.String(); !strings.Contains(s, "no audio from VoIP.ms") || !strings.Contains(s, "sendingTo="+addr.String()) {
		t.Fatalf("silence not logged: %q", s)
	}
	log.Reset()
	b.fromVoIPms.Add(1)
	b.checkSilent()
	if log.Len() > 0 {
		t.Fatalf("logged a call that has audio: %q", log.String())
	}
}
