package api

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"main/database"
)

const sessionTTL = 90 * 24 * time.Hour

func bearer(r *http.Request) string {
	if t, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); ok {
		return strings.TrimSpace(t)
	}
	return ""
}

func passwordEqual(a, b string) bool {
	ha, hb := sha256.Sum256([]byte(a)), sha256.Sum256([]byte(b))
	return subtle.ConstantTimeCompare(ha[:], hb[:]) == 1
}

// fingerprint identifies the root password without revealing it. Sessions
// carry the one they were made with, so changing the password signs every
// device out.
func fingerprint(pw string) string {
	h := sha256.Sum256([]byte("sippycup-root\x00" + pw))
	return hex.EncodeToString(h[:8])
}

// login trades the root password for a session token.
func (a *API) login(c *gin.Context) {
	if !a.loginLimit.allow(c.ClientIP(), a.now()) {
		abort(c, http.StatusTooManyRequests, "too many attempts, wait a minute")
		return
	}
	var b struct {
		Password string `json:"password"`
	}
	if err := c.ShouldBindJSON(&b); err != nil {
		abort(c, http.StatusBadRequest, "bad json")
		return
	}
	if !passwordEqual(b.Password, a.cfg.RootPassword) {
		abort(c, http.StatusUnauthorized, "wrong password")
		return
	}
	tok := database.NewSecret("sc")
	now := a.now()
	ua := c.Request.UserAgent()
	if len(ua) > 200 {
		ua = ua[:200]
	}
	s := database.Session{
		TokenHash: database.HashSecret(tok), PasswordFP: fingerprint(a.cfg.RootPassword),
		UserAgent: ua, CreatedAt: now, ExpiresAt: now.Add(sessionTTL),
	}
	if err := a.db.Create(&s).Error; err != nil {
		abort(c, http.StatusInternalServerError, "server error")
		return
	}
	a.db.Where("expires_at < ?", now).Delete(&database.Session{})
	c.JSON(http.StatusOK, gin.H{"token": tok, "expiresAt": s.ExpiresAt})
}

func (a *API) validSession(tok string) bool {
	if tok == "" {
		return false
	}
	s, err := database.First[database.Session](a.db.Where("token_hash = ?", database.HashSecret(tok)))
	return err == nil && s != nil && a.now().Before(s.ExpiresAt) && s.PasswordFP == fingerprint(a.cfg.RootPassword)
}

func (a *API) requireSession(c *gin.Context) {
	if !a.validSession(bearer(c.Request)) {
		abort(c, http.StatusUnauthorized, "sign in again")
		return
	}
	c.Next()
}

func (a *API) logout(c *gin.Context) {
	a.db.Where("token_hash = ?", database.HashSecret(bearer(c.Request))).Delete(&database.Session{})
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// limiter allows n attempts per key per window.
type limiter struct {
	n      int
	window time.Duration
	mu     sync.Mutex
	hits   map[string][]time.Time
}

func newLimiter(n int, window time.Duration) *limiter {
	return &limiter{n: n, window: window, hits: map[string][]time.Time{}}
}

func (l *limiter) allow(key string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	recent := l.hits[key][:0]
	for _, t := range l.hits[key] {
		if now.Sub(t) < l.window {
			recent = append(recent, t)
		}
	}
	if len(recent) >= l.n {
		l.hits[key] = recent
		return false
	}
	l.hits[key] = append(recent, now)
	if len(l.hits) > 10000 { // don't grow forever under a spray of IPs
		l.hits = map[string][]time.Time{key: l.hits[key]}
	}
	return true
}
