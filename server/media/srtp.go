package media

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/pion/srtp/v3"
)

// SRTP on the VoIP.ms leg, keyed the SDES way (RFC 4568): each side puts
// its own master key in its SDP as a=crypto, and the SDP itself is kept
// secret by SIP over TLS. VoIP.ms (Encrypted SIP Traffic) requires it and
// refuses plain RTP.
//
// Every packet carries an HMAC tag made with the sender's key, so audio
// that doesn't authenticate is dropped: nobody without VoIP.ms's key can
// inject sound, whatever address they send from.

// suites we take, best first: both are AES-128 counter mode with an
// HMAC-SHA1 tag of 80 or 32 bits.
var suites = map[string]srtp.ProtectionProfile{
	"AES_CM_128_HMAC_SHA1_80": srtp.ProtectionProfileAes128CmHmacSha1_80,
	"AES_CM_128_HMAC_SHA1_32": srtp.ProtectionProfileAes128CmHmacSha1_32,
}

const (
	defaultSuite = "AES_CM_128_HMAC_SHA1_80"
	masterKeyLen = 16
	saltLen      = 14
	// replayWindow is how many recent packets SRTP remembers, so a
	// recorded packet sent again is dropped.
	replayWindow = 128
)

// Crypto is one a=crypto line.
type Crypto struct {
	Tag   int
	Suite string
	Key   []byte // master key, then master salt (30 bytes)
}

// Line renders it for SDP.
func (c Crypto) Line() string {
	return "a=crypto:" + strconv.Itoa(c.Tag) + " " + c.Suite + " inline:" + base64.StdEncoding.EncodeToString(c.Key)
}

// parseCrypto reads "a=crypto:<tag> <suite> inline:<key>[|lifetime][|mki]".
// Suites we don't take, and keys with an MKI, are skipped (ok false).
func parseCrypto(line string) (Crypto, bool) {
	f := strings.Fields(strings.TrimPrefix(line, "a=crypto:"))
	if len(f) < 3 {
		return Crypto{}, false
	}
	tag, err := strconv.Atoi(f[0])
	if err != nil || tag < 0 {
		return Crypto{}, false
	}
	if _, ok := suites[f[1]]; !ok {
		return Crypto{}, false
	}
	params, ok := strings.CutPrefix(f[2], "inline:")
	if !ok {
		return Crypto{}, false
	}
	parts := strings.Split(params, "|")
	for _, p := range parts[1:] {
		if strings.Contains(p, ":") { // an MKI (n:len): one key per packet, which we don't do
			return Crypto{}, false
		}
	}
	key, err := base64.StdEncoding.DecodeString(parts[0])
	if err != nil {
		if key, err = base64.RawStdEncoding.DecodeString(parts[0]); err != nil {
			return Crypto{}, false
		}
	}
	if len(key) != masterKeyLen+saltLen {
		return Crypto{}, false
	}
	return Crypto{Tag: tag, Suite: f[1], Key: key}, true
}

// newKey is a fresh master key and salt.
func newKey() ([]byte, error) {
	k := make([]byte, masterKeyLen+saltLen)
	_, err := rand.Read(k)
	return k, err
}

// context is an SRTP context for one direction.
func context(c Crypto) (*srtp.Context, error) {
	p, ok := suites[c.Suite]
	if !ok {
		return nil, fmt.Errorf("srtp suite %s isn't supported", c.Suite)
	}
	return srtp.CreateContext(c.Key[:masterKeyLen], c.Key[masterKeyLen:], p, srtp.SRTPReplayProtection(replayWindow))
}

var errNoSRTP = errors.New("VoIP.ms didn't offer SRTP (AES_CM_128_HMAC_SHA1_80 or _32) though the line uses TLS")
