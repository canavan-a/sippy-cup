package api

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"main/database"
	"main/phone"
	"main/voip"
)

// TextReceived stores an SMS that came in on one of our lines and pushes it
// to every open app. A VoIP.ms retransmit (same Call-ID) is dropped.
func (a *API) TextReceived(line, from, body, callID string) {
	if a.cfg.VoIPms.WebhookOn() && a.recentCopy(line, from, body, false) {
		return // the webhook delivered it first
	}
	m := database.Message{
		ID: database.NewID(), Line: line, Direction: database.In, Peer: from, Body: body,
		Status: database.StatusReceived, SIPCallID: callID, CreatedAt: a.now(),
	}
	if err := a.db.Omit("Media").Create(&m).Error; err != nil {
		if errors.Is(err, gorm.ErrDuplicatedKey) {
			return
		}
		a.log.Error("save text", "error", err)
		return
	}
	a.hub.send(gin.H{"type": "message", "message": m})
}

type threadSummary struct {
	Line      string    `json:"line"`
	Peer      string    `json:"peer"`
	Body      string    `json:"body"`
	Direction string    `json:"direction"`
	Status    string    `json:"status"`
	CreatedAt time.Time `json:"createdAt"`
	Unread    int       `json:"unread"`
}

// threads is one row per conversation (our line + their number), newest
// first: every line's, or one line's with ?line=.
func (a *API) threads(c *gin.Context) {
	filter, args := "", []any{}
	if c.Query("line") != "" {
		l, ok := a.lineParam(c)
		if !ok {
			return
		}
		filter, args = "AND m.line = ?", append(args, l.ID)
	}
	var list []threadSummary
	err := a.db.Raw(`
		SELECT m.line, m.peer, m.body, m.direction, m.status, m.created_at,
		       (SELECT COUNT(*) FROM messages u
		         WHERE u.line = m.line AND u.peer = m.peer AND u.direction = 'in' AND u.read_at IS NULL) AS unread
		  FROM messages m
		 WHERE m.id = (SELECT x.id FROM messages x WHERE x.line = m.line AND x.peer = m.peer
		                ORDER BY x.created_at DESC, x.id DESC LIMIT 1) `+filter+`
		 ORDER BY m.created_at DESC
		 LIMIT 500`, args...).Scan(&list).Error
	if err != nil {
		abort(c, http.StatusInternalServerError, "server error")
		return
	}
	if list == nil {
		list = []threadSummary{}
	}
	c.JSON(http.StatusOK, gin.H{"threads": list})
}

func peerParam(c *gin.Context) (string, bool) {
	p, ok := phone.Normalize(c.Param("peer"))
	if !ok {
		abort(c, http.StatusBadRequest, "that isn't a US or Canadian number")
	}
	return p, ok
}

// thread is one conversation (?line=, default the first), oldest first (the
// last 500 texts).
func (a *API) thread(c *gin.Context) {
	peer, ok := peerParam(c)
	if !ok {
		return
	}
	line, ok := a.lineParam(c)
	if !ok {
		return
	}
	var list []database.Message
	err := a.db.Preload("Media", func(db *gorm.DB) *gorm.DB { return db.Order("position") }).Where("line = ? AND peer = ?", line.ID, peer).Order("created_at DESC, id DESC").Limit(500).Find(&list).Error
	if err != nil {
		abort(c, http.StatusInternalServerError, "server error")
		return
	}
	for i, j := 0, len(list)-1; i < j; i, j = i+1, j-1 {
		list[i], list[j] = list[j], list[i]
	}
	c.JSON(http.StatusOK, gin.H{"line": line.ID, "peer": peer, "messages": list})
}

func (a *API) markRead(c *gin.Context) {
	peer, ok := peerParam(c)
	if !ok {
		return
	}
	line, ok := a.lineParam(c)
	if !ok {
		return
	}
	err := a.db.Model(&database.Message{}).
		Where("line = ? AND peer = ? AND direction = ? AND read_at IS NULL", line.ID, peer, database.In).
		Update("read_at", a.now()).Error
	if err != nil {
		abort(c, http.StatusInternalServerError, "server error")
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// sendText stores the text as "sending", returns it, and sends it in the
// background; its status change arrives over the WebSocket. With
// attachments it goes as an MMS through the VoIP.ms API, otherwise as SMS
// over SIP. ?line= picks the number it goes from (default the first).
func (a *API) sendText(c *gin.Context) {
	peer, ok := peerParam(c)
	if !ok {
		return
	}
	line, ok := a.lineParam(c)
	if !ok {
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 8<<20)
	var b struct {
		Body  string       `json:"body"`
		Media []attachment `json:"media"`
	}
	if err := c.ShouldBindJSON(&b); err != nil {
		abort(c, http.StatusBadRequest, "bad json (or attachments too big)")
		return
	}
	body := strings.TrimSpace(b.Body)
	files, types, err := decodeAttachments(b.Media)
	if err != nil {
		abort(c, http.StatusBadRequest, err.Error())
		return
	}
	if body == "" && len(files) == 0 {
		abort(c, http.StatusBadRequest, "the text is empty")
		return
	}
	if len(files) > 0 && a.MMS == nil {
		abort(c, http.StatusServiceUnavailable, "picture messages need the VoIP.ms API set up on the server (SIPPYCUP_API_USER and SIPPYCUP_API_PASSWORD)")
		return
	}
	if n := utf8.RuneCountInString(body); n > voip.MaxTextLength {
		abort(c, http.StatusBadRequest, "that's too long to text")
		return
	}
	m := database.Message{
		ID: database.NewID(), Line: line.ID, Direction: database.Out, Peer: peer, Body: body,
		Status: database.StatusSending, CreatedAt: a.now(),
	}
	if err := a.db.Omit("Media").Create(&m).Error; err != nil {
		abort(c, http.StatusInternalServerError, "server error")
		return
	}
	for i, f := range files {
		md, err := a.storeMedia(m.ID, i, types[i], f)
		if err != nil {
			a.log.Error("store media", "error", err)
			abort(c, http.StatusInternalServerError, "server error")
			return
		}
		m.Media = append(m.Media, *md)
	}
	a.hub.send(gin.H{"type": "message", "message": m})
	c.JSON(http.StatusOK, gin.H{"message": m})

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		m.Status = database.StatusSent
		var err error
		if len(files) > 0 {
			_, err = a.MMS.SendMMS(ctx, line.ID, peer, body, files)
		} else {
			err = line.SIP.SendText(ctx, peer, body)
		}
		if err != nil {
			m.Status, m.Error = database.StatusFailed, err.Error()
			a.log.Warn("text failed", "from", line.ID, "to", peer, "error", err)
		}
		if err := a.db.Model(&database.Message{}).Where("id = ?", m.ID).
			Updates(map[string]any{"status": m.Status, "error": m.Error}).Error; err != nil {
			a.log.Error("save text status", "error", err)
		}
		if a.messageExists(m.ID) {
			a.hub.send(gin.H{"type": "message", "message": m})
		}
	}()
}

// deleteMessage removes one text, sent or received, with its attachments,
// here and in every open app. The other person's copy is out of reach: SMS
// has no unsend.
func (a *API) deleteMessage(c *gin.Context) {
	m, err := database.First[database.Message](a.db.Preload("Media").Where("id = ?", c.Param("id")))
	if err != nil {
		abort(c, http.StatusInternalServerError, "server error")
		return
	}
	if m == nil { // already gone (deleted in another app, say)
		c.JSON(http.StatusOK, gin.H{"ok": true})
		return
	}
	err = a.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("message_id = ?", m.ID).Delete(&database.Media{}).Error; err != nil {
			return err
		}
		return tx.Where("id = ?", m.ID).Delete(&database.Message{}).Error
	})
	if err != nil {
		a.log.Error("delete text", "error", err)
		abort(c, http.StatusInternalServerError, "server error")
		return
	}
	for _, md := range m.Media {
		if err := os.Remove(filepath.Join(a.mediaDir(), md.ID)); err != nil && !errors.Is(err, os.ErrNotExist) {
			a.log.Warn("delete attachment", "error", err)
		}
	}
	a.hub.send(gin.H{"type": "deleted", "message": gin.H{"id": m.ID, "line": m.Line, "peer": m.Peer}})
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// messageExists tells background work whether its text was deleted meanwhile,
// so finishing doesn't bring it back in the apps.
func (a *API) messageExists(id string) bool {
	var n int64
	a.db.Model(&database.Message{}).Where("id = ?", id).Count(&n)
	return n > 0
}
