package turnserver

import (
	"net"
	"testing"
	"time"

	"github.com/pion/turn/v5"
)

const secret = "turn-secret-for-tests"

// a public IP the test host doesn't have: the relay must turn it into loopback
const fakePublic = "203.0.113.7"

func freeTCPPort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

func start(t *testing.T) string {
	t.Helper()
	port := freeTCPPort(t)
	addr := net.JoinHostPort("127.0.0.1", itoa(port))
	s, err := Start(Config{TCPAddr: addr, PublicIP: fakePublic, LocalIP: "127.0.0.1", Secret: secret})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return addr
}

func itoa(n int) string {
	return (&net.UDPAddr{Port: n}).String()[1:]
}

// client speaks TURN to server over TCP, as browsers do once the bridge in
// front has taken TLS off.
func client(t *testing.T, server, user, pass string) (*turn.Client, net.PacketConn) {
	t.Helper()
	tcp, err := net.Dial("tcp4", server)
	if err != nil {
		t.Fatal(err)
	}
	conn := turn.NewSTUNConn(tcp)
	c, err := turn.NewClient(&turn.ClientConfig{
		STUNServerAddr: server, TURNServerAddr: server, Conn: conn,
		Username: user, Password: pass, Realm: "sippy",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Listen(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		c.Close()
		_ = conn.Close()
	})
	return c, conn
}

func TestRelayOnlyToOurAudioPort(t *testing.T) {
	server := start(t)

	// our audio port: an echo on loopback
	audio, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer audio.Close()
	audioPort := audio.LocalAddr().(*net.UDPAddr).Port
	go func() {
		buf := make([]byte, 1500)
		for {
			n, from, err := audio.ReadFrom(buf)
			if err != nil {
				return
			}
			_, _ = audio.WriteTo(append([]byte("echo:"), buf[:n]...), from)
		}
	}()

	user, pass, _ := turn.GenerateLongTermTURNRESTCredentials(secret, "someone", time.Hour)
	c, _ := client(t, server, user, pass)
	relay, err := c.Allocate()
	if err != nil {
		t.Fatalf("allocate: %v", err)
	}
	defer relay.Close()
	if ip := relay.LocalAddr().(*net.UDPAddr).IP.String(); ip != fakePublic {
		t.Errorf("relay says it's on %s, want the public IP", ip)
	}

	// to our public address: reaches it on loopback, and the reply
	// comes back as if from the public address
	public := &net.UDPAddr{IP: net.ParseIP(fakePublic), Port: audioPort}
	if _, err := relay.WriteTo([]byte("hi"), public); err != nil {
		t.Fatalf("write: %v", err)
	}
	_ = relay.SetReadDeadline(time.Now().Add(3 * time.Second))
	buf := make([]byte, 1500)
	n, from, err := relay.ReadFrom(buf)
	if err != nil || string(buf[:n]) != "echo:hi" {
		t.Fatalf("reply = %q %v", buf[:n], err)
	}
	if from.(*net.UDPAddr).IP.String() != fakePublic {
		t.Errorf("reply from %v, want the public IP", from)
	}

	// anywhere else is refused: no open proxy
	if _, err := relay.WriteTo([]byte("hi"), &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: audioPort}); err == nil {
		_ = relay.SetReadDeadline(time.Now().Add(500 * time.Millisecond))
		if _, _, err := relay.ReadFrom(buf); err == nil {
			t.Error("relayed to an address other than our audio port")
		}
	}
}

func TestWrongCredentialsRefused(t *testing.T) {
	server := start(t)
	user, _, _ := turn.GenerateLongTermTURNRESTCredentials(secret, "someone", time.Hour)
	c, _ := client(t, server, user, "wrong")
	if _, err := c.Allocate(); err == nil {
		t.Error("allocated with a wrong password")
	}
	old, pass, _ := turn.GenerateLongTermTURNRESTCredentials(secret, "someone", -time.Minute)
	c2, _ := client(t, server, old, pass)
	if _, err := c2.Allocate(); err == nil {
		t.Error("allocated with expired credentials")
	}
}

func TestNoUDP(t *testing.T) {
	server := start(t)
	// nothing answers TURN over UDP on the port
	conn, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	user, pass, _ := turn.GenerateLongTermTURNRESTCredentials(secret, "x", time.Hour)
	c, err := turn.NewClient(&turn.ClientConfig{
		STUNServerAddr: server, TURNServerAddr: server, Conn: conn,
		Username: user, Password: pass, Realm: "sippy", RTO: 100 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err := c.Listen(); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Allocate(); err == nil {
		t.Error("allocated over UDP")
	}
}
