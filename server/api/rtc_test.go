package api

import (
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base64"
	"strconv"
	"strings"
	"testing"
	"time"
)

// /v1/rtc gives each signed-in app its own short-lived TURN login, over TLS
// only, signed with the relay's secret; nobody else gets one.
func TestRTCGivesTURNLogins(t *testing.T) {
	a, srv, _ := setup(t)
	a.cfg.Media.STUN = []string{"stun:stun.example.com:19302"}
	a.cfg.Media.TURN.Host, a.cfg.Media.TURN.Port, a.cfg.Media.TURN.Secret = "turn.example.com", 5349, "turn-secret-for-tests"

	if code := call(t, srv, "GET", "/v1/rtc", "", nil, nil); code != 401 {
		t.Fatalf("no session: %d", code)
	}
	tok := login(t, srv)
	type server struct {
		URLs       []string `json:"urls"`
		Username   string   `json:"username"`
		Credential string   `json:"credential"`
	}
	get := func() server {
		var out struct{ IceServers []server }
		if code := call(t, srv, "GET", "/v1/rtc", tok, nil, &out); code != 200 || len(out.IceServers) != 2 {
			t.Fatalf("rtc: %d %+v", code, out)
		}
		return out.IceServers[1]
	}
	s := get()
	if len(s.URLs) != 1 || s.URLs[0] != "turns:turn.example.com:5349?transport=tcp" {
		t.Fatalf("TURN URL: %v", s.URLs)
	}
	// TURN REST: "<expiry>:<opaque id>", password HMAC-SHA1(secret, username)
	exp, id, ok := strings.Cut(s.Username, ":")
	n, err := strconv.ParseInt(exp, 10, 64)
	if !ok || err != nil || len(id) != 24 {
		t.Fatalf("username %q", s.Username)
	}
	if left := time.Until(time.Unix(n, 0)); left < turnTTL-time.Minute || left > turnTTL {
		t.Fatalf("login lasts %v", left)
	}
	mac := hmac.New(sha1.New, []byte("turn-secret-for-tests"))
	mac.Write([]byte(s.Username))
	if s.Credential != base64.StdEncoding.EncodeToString(mac.Sum(nil)) {
		t.Fatal("credential isn't signed with the relay's secret")
	}
	if get().Username == s.Username {
		t.Fatal("logins should be fresh each time")
	}
}
