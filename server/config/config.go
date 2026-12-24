// Package config reads the server's settings from SIPPYCUP_* environment
// variables (a .env file in dev; systemd's environment in production).
package config

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"main/phone"
)

type Config struct {
	// HTTPAddr serves the API and the web app (plain HTTP; put TLS in front).
	HTTPAddr string
	DataDir  string
	DBPath   string
	// StaticDir, when set, serves the built web client next to the API.
	StaticDir string
	// RootPassword signs in to the app. Read from SIPPYCUP_ROOT_PASSWORD_FILE
	// (or SIPPYCUP_ROOT_PASSWORD, for dev).
	RootPassword string

	// Lines are our numbers, one VoIP.ms sub account each (see LoadLines).
	// The first is the default for anything that doesn't name one.
	Lines  []SIP
	Media  Media
	VoIPms VoIPms
}

// Media is how call audio gets between VoIP.ms, the server and the apps.
type Media struct {
	// RTPMin..RTPMax is the UDP range for audio to and from VoIP.ms. No port
	// forwarding needed: we send first, and VoIP.ms (NAT=yes) answers to
	// where our audio comes from.
	RTPMin, RTPMax int
	// WebRTCPort is the one UDP port for audio to and from the apps (every
	// call shares it). Behind Super Matrix: a public UDP bridge on the same
	// port, with PublicIP the bridge's address.
	WebRTCPort int
	// PublicIP is announced to the apps, for a server behind 1:1 NAT.
	PublicIP string
	// RTPPublicPort, if set, is the first port of a Super Matrix public UDP
	// bridge range that leads to RTPMin..RTPMax here (same count, in order):
	// VoIP.ms's audio then comes in through Super Matrix, at PublicIP.
	RTPPublicPort int
	// WebRTCPublicPort, if set, is the port apps reach WebRTCPort at on
	// PublicIP: a Super Matrix bridge on this same box owns that port.
	WebRTCPublicPort int
	// STUN helps both ends find their public address.
	STUN []string
	// TURN is our own relay (media/turnserver), for apps on networks that
	// block UDP: on when TURNHost is set.
	TURN TURN
}

// TURN is the built-in TURN server: plain TCP here, behind a front that
// terminates TLS (Super Matrix's TLS bridge), so apps reach it as
// turns:Host:Port. Apps get short-lived logins from /v1/rtc, signed with
// Secret, so only signed-in apps can use it.
type TURN struct {
	// Host is the DNS name where TLS ends (the bridge), as apps dial it.
	Host string
	// Port is the TLS port apps dial on Host (default 5349).
	Port int
	// Listen is where the plain TCP side listens (default ":5349"), for the
	// bridge to forward to.
	Listen string
	// Secret signs the logins. Random at each start unless set: logins only
	// last a day, so a restart just means the next call fetches new ones.
	Secret string
}

// On reports whether the TURN server runs.
func (t TURN) On() bool { return t.Host != "" }

// VoIPms is the account REST API (MMS out) and the DID's webhook (MMS in).
type VoIPms struct {
	// APIUser is the account's email; APIPassword the API password set under
	// Main Menu → SOAP and REST/JSON API (not the portal password). The
	// server's public IP must be on that page's allow list.
	APIUser, APIPassword string
	// WebhookSecret is the last part of the webhook URL given to VoIP.ms:
	// https://host/v1/hook/voipms/<secret>?to={TO}&from={FROM}&…
	WebhookSecret string
}

func (v VoIPms) APIOn() bool     { return v.APIUser != "" && v.APIPassword != "" }
func (v VoIPms) WebhookOn() bool { return len(v.WebhookSecret) >= 16 }

// SIP is one VoIP.ms sub account the server registers as: one of our
// numbers ("lines"). Calls and texts out of a sub account come from the DID
// whose SMS and caller ID are set to it in the portal, so each number gets
// its own sub account and its own SIP registration.
type SIP struct {
	// Name is what the app calls the line ("Personal", "Work"); optional.
	Name string
	// Server is the VoIP.ms POP, e.g. newyork3.voip.ms. The DID's POP in the
	// portal must match, or inbound calls and texts go elsewhere.
	Server string
	// Port on Server (5060 for UDP, 5061 for TLS).
	Port int
	// Transport is "udp" (plain SIP) or "tls" (SIP over TLS, for a sub account
	// with Encrypted SIP Traffic on: VoIP.ms then also requires SRTP, and
	// refuses plain RTP).
	Transport string
	// TLSCAFile, if set, is the only CA trusted for Server's certificate
	// (tests and dev); otherwise the system's roots.
	TLSCAFile string
	// User is the sub account, e.g. 592487_monkey.
	User string
	// Password is the sub account's SIP password, read from
	// SIPPYCUP_SIP_PASSWORD_FILE (or SIPPYCUP_SIP_PASSWORD, for dev).
	Password string
	// DID is our number in E.164 (+15185953475): the From of outgoing texts
	// and calls.
	DID string
	// Listen is the local UDP address for SIP. Registration and everything
	// VoIP.ms sends us use this one socket, which is what keeps a NAT
	// pinhole open.
	Listen string
}

// TLS reports whether the line speaks SIP over TLS (and so SRTP).
func (s SIP) TLS() bool { return s.Transport == "tls" }

// On reports whether SIP is configured. Without it the server still runs
// (the app works, sending fails), which is handy for UI work.
func (s SIP) On() bool { return s.User != "" && s.Password != "" }

func Load() (Config, error) {
	c := Config{
		HTTPAddr:  env("SIPPYCUP_HTTP_ADDR", "127.0.0.1:8090"),
		DataDir:   env("SIPPYCUP_DATA_DIR", "/var/lib/sippycup"),
		StaticDir: os.Getenv("SIPPYCUP_STATIC_DIR"),
	}
	var err error
	if c.Media.RTPMin, c.Media.RTPMax, err = portRange("SIPPYCUP_RTP_PORTS", "10000-10199"); err != nil {
		return c, err
	}
	if c.Media.WebRTCPort, err = port("SIPPYCUP_WEBRTC_PORT", "10200"); err != nil {
		return c, err
	}
	c.Media.PublicIP = os.Getenv("SIPPYCUP_PUBLIC_IP")
	if os.Getenv("SIPPYCUP_WEBRTC_PUBLIC_PORT") != "" {
		if c.Media.WebRTCPublicPort, err = port("SIPPYCUP_WEBRTC_PUBLIC_PORT", ""); err != nil {
			return c, err
		}
		if net.ParseIP(c.Media.PublicIP).To4() == nil {
			return c, errors.New("SIPPYCUP_WEBRTC_PUBLIC_PORT needs SIPPYCUP_PUBLIC_IP (an IPv4 address)")
		}
	}
	if os.Getenv("SIPPYCUP_RTP_PUBLIC_PORT") != "" {
		if c.Media.RTPPublicPort, err = port("SIPPYCUP_RTP_PUBLIC_PORT", ""); err != nil {
			return c, err
		}
		if net.ParseIP(c.Media.PublicIP).To4() == nil {
			return c, errors.New("SIPPYCUP_RTP_PUBLIC_PORT needs SIPPYCUP_PUBLIC_IP (an IPv4 address): the bridge's address, given to VoIP.ms for call audio")
		}
		if last := c.Media.RTPPublicPort + c.Media.RTPMax - c.Media.RTPMin; last > 65535 {
			return c, fmt.Errorf("SIPPYCUP_RTP_PUBLIC_PORT %d with %d RTP ports runs past 65535", c.Media.RTPPublicPort, c.Media.RTPMax-c.Media.RTPMin+1)
		}
	}
	for _, s := range strings.Split(env("SIPPYCUP_STUN", "stun:stun.l.google.com:19302"), ",") {
		if s = strings.TrimSpace(s); s != "" && s != "none" {
			c.Media.STUN = append(c.Media.STUN, s)
		}
	}
	if c.Media.TURN, err = loadTURN(c.Media.PublicIP); err != nil {
		return c, err
	}
	if c.VoIPms.APIUser, err = secret("SIPPYCUP_API_USER"); err != nil {
		return c, err
	}
	if c.VoIPms.APIPassword, err = secret("SIPPYCUP_API_PASSWORD"); err != nil {
		return c, err
	}
	if c.VoIPms.WebhookSecret, err = secret("SIPPYCUP_WEBHOOK_SECRET"); err != nil {
		return c, err
	}
	if s := c.VoIPms.WebhookSecret; s != "" && len(s) < 16 {
		return c, errors.New("SIPPYCUP_WEBHOOK_SECRET(_FILE) must be at least 16 characters (it's the webhook's only lock)")
	}

	c.DBPath = filepath.Join(c.DataDir, "sippycup.db")

	if c.RootPassword, err = secret("SIPPYCUP_ROOT_PASSWORD"); err != nil {
		return c, err
	}
	if len(c.RootPassword) < 8 {
		return c, errors.New("SIPPYCUP_ROOT_PASSWORD(_FILE) must be at least 8 characters")
	}
	if c.Lines, err = loadLines(); err != nil {
		return c, err
	}
	return c, nil
}

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// secret reads KEY_FILE if set (systemd credentials, agenix, …), else KEY.
func secret(key string) (string, error) {
	if path := os.Getenv(key + "_FILE"); path != "" {
		b, err := os.ReadFile(path)
		if err != nil {
			return "", fmt.Errorf("%s_FILE: %w", key, err)
		}
		return strings.TrimSpace(string(b)), nil
	}
	return os.Getenv(key), nil
}

// portRange reads "min-max".
func portRange(key, def string) (int, int, error) {
	v := env(key, def)
	lo, hi, ok := strings.Cut(v, "-")
	a, err1 := strconv.Atoi(strings.TrimSpace(lo))
	b, err2 := strconv.Atoi(strings.TrimSpace(hi))
	if !ok || err1 != nil || err2 != nil || a < 1024 || b > 65535 || b-a < 3 {
		return 0, 0, fmt.Errorf("%s %q should be a range like %s", key, v, def)
	}
	return a, b, nil
}

// port reads a UDP/TCP port number.
func port(key, def string) (int, error) {
	v := env(key, def)
	n, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil || n < 1024 || n > 65535 {
		return 0, fmt.Errorf("%s %q should be a port number from 1024 to 65535", key, v)
	}
	return n, nil
}

// loadTURN reads the built-in TURN server's settings (off without
// SIPPYCUP_TURN_HOST). It needs the public IP: that's the only address its
// relays may reach.
func loadTURN(publicIP string) (TURN, error) {
	t := TURN{Host: strings.TrimSpace(os.Getenv("SIPPYCUP_TURN_HOST"))}
	if !t.On() {
		return t, nil
	}
	if net.ParseIP(publicIP).To4() == nil {
		return t, errors.New("SIPPYCUP_TURN_HOST needs SIPPYCUP_PUBLIC_IP (an IPv4 address): the TURN relay may only reach this server's own audio port there")
	}
	var err error
	if t.Port, err = port("SIPPYCUP_TURN_PORT", "5349"); err != nil {
		return t, err
	}
	t.Listen = env("SIPPYCUP_TURN_LISTEN", ":"+strconv.Itoa(t.Port))
	if t.Secret, err = secret("SIPPYCUP_TURN_SECRET"); err != nil {
		return t, err
	}
	if t.Secret == "" {
		b := make([]byte, 32)
		if _, err := rand.Read(b); err != nil {
			return t, err
		}
		t.Secret = hex.EncodeToString(b)
	} else if len(t.Secret) < 16 {
		return t, errors.New("SIPPYCUP_TURN_SECRET(_FILE) must be at least 16 characters")
	}
	return t, nil
}

func envInt(key string, def int) int {
	if n, err := strconv.Atoi(os.Getenv(key)); err == nil && n > 0 {
		return n
	}
	return def
}

// maxLines is how many SIPPYCUP_LINE<n>_ prefixes are looked at.
const maxLines = 9

// loadLines reads our numbers. Line 1 is SIPPYCUP_SIP_USER,
// SIPPYCUP_SIP_PASSWORD(_FILE), SIPPYCUP_DID, … (or the same keys with a
// SIPPYCUP_LINE1_ prefix: SIPPYCUP_LINE1_SIP_USER, …). Lines 2 to 9 use
// SIPPYCUP_LINE<n>_, e.g.
//
//	SIPPYCUP_LINE2_NAME=Work
//	SIPPYCUP_LINE2_DID=+15185550142
//	SIPPYCUP_LINE2_SIP_USER=592487_work
//	SIPPYCUP_LINE2_SIP_PASSWORD_FILE=/run/credentials/sippycup.service/line2
//
// SIP_SERVER and SIP_PORT default to line 1's; SIP_LISTEN to line 1's
// address with the port moved up by n-1 (5062, 5063, …), since each line
// needs its own socket.
func loadLines() ([]SIP, error) {
	var lines []SIP
	// Defaults for every line: line 1's settings (the unprefixed keys).
	first := SIP{Server: env("SIPPYCUP_SIP_SERVER", "newyork3.voip.ms"), Transport: strings.ToLower(env("SIPPYCUP_SIP_TRANSPORT", "udp")), Listen: env("SIPPYCUP_SIP_LISTEN", "0.0.0.0:5062"), TLSCAFile: os.Getenv("SIPPYCUP_SIP_TLS_CA_FILE")}
	first.Port = envInt("SIPPYCUP_SIP_PORT", defaultSIPPort(first.Transport))
	dids, listens := map[string]int{}, map[string]int{}
	for n := 1; n <= maxLines; n++ {
		get := func(key string) string {
			v := os.Getenv(fmt.Sprintf("SIPPYCUP_LINE%d_%s", n, key))
			if v == "" && n == 1 {
				v = os.Getenv("SIPPYCUP_" + key)
			}
			return v
		}
		user := get("SIP_USER")
		if user == "" {
			continue
		}
		l := SIP{Name: strings.TrimSpace(get("NAME")), User: user}
		var err error
		key := fmt.Sprintf("SIPPYCUP_LINE%d_SIP_PASSWORD", n)
		if os.Getenv(key) == "" && os.Getenv(key+"_FILE") == "" && n == 1 {
			key = "SIPPYCUP_SIP_PASSWORD"
		}
		if l.Password, err = secret(key); err != nil {
			return nil, err
		}
		if l.Password == "" {
			return nil, fmt.Errorf("line %d (%s): no SIP password (%s or %s_FILE)", n, user, key, key)
		}
		did, ok := phone.Normalize(get("DID"))
		if !ok {
			return nil, fmt.Errorf("line %d (%s): DID %q isn't a North American number", n, user, get("DID"))
		}
		l.DID = did
		if i, dup := dids[did]; dup {
			return nil, fmt.Errorf("lines %d and %d have the same DID %s", i, n, did)
		}
		dids[did] = n

		l.Server = firstOf(get("SIP_SERVER"), first.Server)
		l.Transport = strings.ToLower(firstOf(get("SIP_TRANSPORT"), first.Transport))
		if l.Transport != "udp" && l.Transport != "tls" {
			return nil, fmt.Errorf("line %d (%s): SIP_TRANSPORT %q should be udp or tls", n, user, l.Transport)
		}
		l.TLSCAFile = first.TLSCAFile
		l.Port = first.Port
		if l.Transport != first.Transport && os.Getenv("SIPPYCUP_SIP_PORT") == "" {
			l.Port = defaultSIPPort(l.Transport)
		}
		if p, err := strconv.Atoi(get("SIP_PORT")); err == nil && p > 0 {
			l.Port = p
		}
		l.Listen = get("SIP_LISTEN")
		if l.Listen == "" {
			if l.Listen, err = shiftPort(first.Listen, n-1); err != nil {
				return nil, err
			}
		}
		if i, dup := listens[l.Listen]; dup {
			return nil, fmt.Errorf("lines %d and %d both listen on %s (set SIPPYCUP_LINE%d_SIP_LISTEN)", i, n, l.Listen, n)
		}
		listens[l.Listen] = n
		if n == 1 {
			first = l
		}
		lines = append(lines, l)
	}
	return lines, nil
}

// defaultSIPPort is VoIP.ms's port for a transport.
func defaultSIPPort(transport string) int {
	if strings.EqualFold(transport, "tls") {
		return 5061
	}
	return 5060
}

func firstOf(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}

// shiftPort is host:port with the port moved up by k.
func shiftPort(addr string, k int) (string, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return "", fmt.Errorf("SIP listen address %q: %w", addr, err)
	}
	p, err := strconv.Atoi(port)
	if err != nil {
		return "", fmt.Errorf("SIP listen address %q: bad port", addr)
	}
	return net.JoinHostPort(host, strconv.Itoa(p+k)), nil
}
