// Package turnserver is the server's TURN relay, for apps that can't reach
// its audio port directly (networks that block UDP). Modeled on uup-chat's
// (uup-chat/server/media/turnserver).
//
// It listens on TCP only, behind a front that terminates TLS (Super Matrix's
// TLS bridge, turns:), so nothing about a TURN session, the username
// included, crosses the network in the clear. Credentials are the TURN REST
// kind (short-lived, signed, nothing stored; /v1/rtc hands them to signed-in
// apps), and the only peer a relay may reach is this server's own audio
// port: our public IP, which this host reaches on loopback. So it can't be
// used as an open proxy, and relayed audio never leaves the machine.
package turnserver

import (
	"errors"
	"fmt"
	"net"

	"github.com/pion/logging"
	"github.com/pion/turn/v5"
)

// Config is how the TURN server is set up.
type Config struct {
	// where to listen, TCP (e.g. ":5349"): plain, since TLS ends in front
	TCPAddr string
	// the server's public IP: the only peer allowed, and the address relays
	// say they're on
	PublicIP string
	// where this host reaches its own audio port (127.0.0.1)
	LocalIP string
	// PublicPort and LocalPort, if set: the audio port as the apps know it
	// (a bridge's, on PublicIP) and where it really listens on LocalIP
	PublicPort, LocalPort int
	// the TURN REST secret
	Secret string
	Realm  string
}

// Server is a running TURN server.
type Server struct {
	srv *turn.Server
}

// Start listens and serves until Close.
func Start(cfg Config) (*Server, error) {
	public := net.ParseIP(cfg.PublicIP)
	local := net.ParseIP(cfg.LocalIP)
	if public == nil || local == nil {
		return nil, errors.New("turn: PublicIP and LocalIP must be IP addresses")
	}
	if cfg.Realm == "" {
		cfg.Realm = "sippy"
	}
	logs := logging.NewDefaultLoggerFactory()
	logs.DefaultLogLevel = logging.LogLevelWarn

	gen := &loopbackRelay{public: public, local: local, pub: cfg.PublicPort, loc: cfg.LocalPort}
	allow := func(_ net.Addr, peer net.IP) bool { return peer.Equal(public) }

	sc := turn.ServerConfig{
		Realm:         cfg.Realm,
		AuthHandler:   turn.LongTermTURNRESTAuthHandler(cfg.Secret, logs.NewLogger("turn")),
		LoggerFactory: logs,
	}
	l, err := net.Listen("tcp4", cfg.TCPAddr)
	if err != nil {
		return nil, fmt.Errorf("turn tcp: %w", err)
	}
	sc.ListenerConfigs = []turn.ListenerConfig{{Listener: l, RelayAddressGenerator: gen, PermissionHandler: allow}}
	srv, err := turn.NewServer(sc)
	if err != nil {
		_ = l.Close()
		return nil, err
	}
	return &Server{srv: srv}, nil
}

// Close stops the server.
func (s *Server) Close() error { return s.srv.Close() }

// loopbackRelay gives each allocation a UDP socket on the loopback
// interface. The relay says it's on the public IP (that's what the browser
// tells the media engine, and traffic to it is really to loopback), and traffic to and
// from the public IP is really to and from loopback.
type loopbackRelay struct {
	public, local net.IP
	pub, loc      int
}

func (g *loopbackRelay) Validate() error { return nil }

func (g *loopbackRelay) AllocatePacketConn(conf turn.AllocateListenerConfig) (net.PacketConn, net.Addr, error) {
	c, err := net.ListenPacket("udp4", net.JoinHostPort(g.local.String(), "0"))
	if err != nil {
		return nil, nil, err
	}
	port := c.LocalAddr().(*net.UDPAddr).Port
	return &swapConn{PacketConn: c, public: g.public, local: g.local, pub: g.pub, loc: g.loc}, &net.UDPAddr{IP: g.public, Port: port}, nil
}

func (g *loopbackRelay) AllocateListener(turn.AllocateListenerConfig) (net.Listener, net.Addr, error) {
	return nil, nil, errors.New("turn: TCP relays are not offered")
}

func (g *loopbackRelay) AllocateConn(turn.AllocateConnConfig) (net.Conn, error) {
	return nil, errors.New("turn: TCP relays are not offered")
}

// swapConn presents loopback as the public IP to the TURN server.
type swapConn struct {
	net.PacketConn
	public, local net.IP
	pub, loc      int // the audio port as known publicly, and locally (0: the same)
}

func (c *swapConn) WriteTo(b []byte, addr net.Addr) (int, error) {
	if u, ok := addr.(*net.UDPAddr); ok && u.IP.Equal(c.public) {
		port := u.Port
		if c.pub != 0 && port == c.pub {
			port = c.loc
		}
		addr = &net.UDPAddr{IP: c.local, Port: port}
	}
	return c.PacketConn.WriteTo(b, addr)
}

func (c *swapConn) ReadFrom(b []byte) (int, net.Addr, error) {
	n, addr, err := c.PacketConn.ReadFrom(b)
	if u, ok := addr.(*net.UDPAddr); ok && u.IP.Equal(c.local) {
		port := u.Port
		if c.pub != 0 && port == c.loc {
			port = c.pub
		}
		addr = &net.UDPAddr{IP: c.public, Port: port}
	}
	return n, addr, err
}
