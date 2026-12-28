// Package api is what the app talks to: root-password sign-in, our lines
// (numbers), text threads per line and peer,
// the call log, and a WebSocket with live events (new texts, delivery
// status, registration state).
package api

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gin-contrib/cors"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"main/config"
	"main/media"
	"main/static"
	"main/version"
	"main/voip"
)

// Line is what the API needs from one SIP line (tests use a fake).
type Line interface {
	State() voip.State
	SendText(ctx context.Context, to, body string) error
	Dial(to string, sdp []byte, setup func(*voip.Call)) (*voip.Call, error)
	MediaIP() string
	// SecureMedia: the line is on SIP over TLS, so calls use SRTP.
	SecureMedia() bool
}

// MMSSender sends picture messages (the VoIP.ms REST API).
type MMSSender interface {
	SendMMS(ctx context.Context, from, to, message string, media [][]byte) (string, error)
}

type API struct {
	db    *gorm.DB
	cfg   config.Config
	lines []*PhoneLine
	log   *slog.Logger
	now   func() time.Time

	loginLimit *limiter
	hub        *hub

	// Media bridges call audio; nil turns calls away.
	Media *media.Engine
	// MMS sends picture messages; nil means texts only.
	MMS MMSSender
	// Voicemail is the VoIP.ms boxes; nil means no voicemail in the apps.
	Voicemail     VoicemailBox
	voicemailOn   atomic.Bool
	voicemailKick chan struct{} // look in the boxes now

	callsMu   sync.Mutex
	liveCalls map[string]*liveCall
}

func New(db *gorm.DB, cfg config.Config, lines []*PhoneLine, log *slog.Logger) *API {
	return &API{
		db: db, cfg: cfg, lines: lines, log: log,
		// UTC, so stored times sort as text in SQLite.
		now:           func() time.Time { return time.Now().UTC() },
		loginLimit:    newLimiter(10, time.Minute),
		hub:           newHub(),
		liveCalls:     map[string]*liveCall{},
		voicemailKick: make(chan struct{}, 1),
	}
}

// Handler serves /health and /v1/* from the API, everything else from the
// web app.
func (a *API) Handler() http.Handler {
	router := a.Router()
	var web http.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte("sippy-cup server " + version.Version + " is running.\nThe web app isn't installed here (SIPPYCUP_STATIC_DIR).\n"))
	})
	if a.cfg.StaticDir != "" {
		web = static.Handler(a.cfg.StaticDir)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/health" || strings.HasPrefix(r.URL.Path, "/v1/") {
			router.ServeHTTP(w, r)
			return
		}
		web.ServeHTTP(w, r)
	})
}

func (a *API) Router() *gin.Engine {
	gin.SetMode(gin.ReleaseMode)
	r := gin.New()
	_ = r.SetTrustedProxies(nil)
	r.Use(gin.Recovery())

	// Any origin: the dev web client runs on another port, and every request
	// is authenticated by bearer token, not cookies.
	cc := cors.DefaultConfig()
	cc.AllowAllOrigins = true
	cc.AllowHeaders = []string{"Content-Type", "Authorization"}
	cc.AllowMethods = []string{"GET", "POST", "PUT", "DELETE", "OPTIONS"}
	r.Use(cors.New(cc))

	r.GET("/health", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"ok": true, "app": "sippycup", "version": version.Version})
	})

	v1 := r.Group("/v1")
	v1.POST("/login", a.login)
	v1.GET("/ws", a.ws)

	authed := v1.Group("", a.requireSession)
	authed.POST("/logout", a.logout)
	authed.GET("/status", a.status)
	authed.GET("/lines", a.listLines)
	authed.GET("/threads", a.threads)
	authed.GET("/threads/:peer", a.thread)
	authed.POST("/threads/:peer", a.sendText)
	authed.POST("/threads/:peer/read", a.markRead)
	authed.DELETE("/messages/:id", a.deleteMessage)
	authed.GET("/contacts", a.listContacts)
	authed.PUT("/contacts/:peer", a.setContact)
	authed.GET("/calls", a.calls)
	authed.POST("/calls", a.dial)
	authed.POST("/calls/:id/answer", a.answerCall)
	authed.POST("/calls/:id/reconnect", a.reconnectCall)
	authed.POST("/calls/:id/hangup", a.hangupCall)
	authed.POST("/calls/:id/dtmf", a.dtmf)
	authed.POST("/calls/:id/quality", a.callQuality)
	authed.POST("/calls/:id/record", a.recordCall)
	authed.GET("/recordings", a.listRecordings)
	authed.DELETE("/recordings/:id", a.deleteRecording)
	v1.GET("/recordings/:id/audio", a.recordingAudio)
	authed.GET("/rtc", a.rtc)
	authed.GET("/voicemails", a.listVoicemails)
	authed.POST("/voicemails/:id/read", a.readVoicemail)
	authed.DELETE("/voicemails/:id", a.deleteVoicemail)
	v1.GET("/voicemails/:id/audio", a.voicemailAudio)
	v1.GET("/media/:id", a.mediaFile)
	v1.GET("/hook/voipms/:secret", a.voipmsHook)
	v1.POST("/hook/voipms/:secret", a.voipmsHook)
	return r
}

func (a *API) status(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"lines": a.lineInfos(), "version": version.Version})
}

func abort(c *gin.Context, code int, msg string) {
	c.AbortWithStatusJSON(code, gin.H{"error": msg})
}
