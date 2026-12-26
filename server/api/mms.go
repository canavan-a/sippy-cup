package api

import (
	"context"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"main/database"
	"main/phone"
	"main/voipms"
)

// Picture messages (MMS).
//
// In: the DID's webhook. In the portal (DID → SMS/MMS → "SMS URL Callback"
// / webhook) set
//
//	https://<server>/v1/hook/voipms/<SIPPYCUP_WEBHOOK_SECRET>?to={TO}&from={FROM}&message={MESSAGE}&id={ID}&date={TIMESTAMP}&media={MEDIA}
//
// and turn on retries: VoIP.ms retries until it gets a 2xx, and the message
// ID dedupes. When the webhook and the SIP link are both on, a plain SMS
// arrives both ways; the second copy is dropped.
//
// Out: the REST API's sendMMS (voipms package).

const maxDownload = 5 << 20

func (a *API) mediaDir() string { return filepath.Join(a.cfg.DataDir, "media") }

func (a *API) voipmsHook(c *gin.Context) {
	secret := a.cfg.VoIPms.WebhookSecret
	if !a.cfg.VoIPms.WebhookOn() || subtle.ConstantTimeCompare([]byte(c.Param("secret")), []byte(secret)) != 1 {
		c.Status(http.StatusNotFound)
		return
	}
	in, err := parseHook(c.Request)
	if err != nil {
		a.log.Warn("voip.ms webhook", "error", err)
		c.String(http.StatusBadRequest, err.Error())
		return
	}
	from, ok := phone.Normalize(in.From)
	if !ok {
		from = in.From
	}
	// Which of our numbers it was sent to. VoIP.ms sends every DID's texts
	// to the same URL; one we don't have a line for goes to the first.
	line := a.lineByID(in.To)
	if line == nil {
		line = a.lineByID("")
		if in.To != "" {
			a.log.Warn("voip.ms webhook for a number with no line", "to", in.To)
		}
	}
	lineID := ""
	if line != nil {
		lineID = line.ID
	}
	if in.ID != "" {
		if dup, _ := database.First[database.Message](a.db.Where("voipms_id = ?", in.ID)); dup != nil {
			c.String(http.StatusAccepted, "ok")
			return
		}
	}
	if len(in.Media) == 0 && a.recentCopy(lineID, from, in.Message, true) {
		c.String(http.StatusAccepted, "ok") // came over SIP already
		return
	}
	m := database.Message{
		ID: database.NewID(), Line: lineID, Direction: database.In, Peer: from, Body: in.Message,
		Status: database.StatusReceived, VoIPmsID: in.ID, CreatedAt: a.now(),
	}
	if err := a.db.Omit("Media").Create(&m).Error; err != nil {
		if errors.Is(err, gorm.ErrDuplicatedKey) {
			c.String(http.StatusAccepted, "ok")
			return
		}
		a.log.Error("save mms", "error", err)
		c.String(http.StatusInternalServerError, "try again")
		return
	}
	c.String(http.StatusAccepted, "ok")
	if len(in.Media) == 0 {
		a.hub.send(gin.H{"type": "message", "message": m})
		return
	}
	// Fetch the attachments after answering, so VoIP.ms isn't kept waiting;
	// the message shows up once they're stored.
	go func() {
		for i, u := range in.Media {
			md, err := a.download(u, m.ID, i)
			if err != nil {
				a.log.Warn("mms media", "url", redactURL(u), "error", err)
				continue
			}
			m.Media = append(m.Media, *md)
		}
		if len(m.Media) == 0 && m.Body == "" {
			m.Body = "(a picture message that couldn't be downloaded)"
			a.db.Model(&database.Message{}).Where("id = ?", m.ID).Update("body", m.Body)
		}
		if a.messageExists(m.ID) {
			a.hub.send(gin.H{"type": "message", "message": m})
		}
	}()
}

// recentCopy reports whether the same text from the same number to the same
// line arrived the other way (webhook vs SIP) in the last ten minutes.
func (a *API) recentCopy(line, peer, body string, viaSIP bool) bool {
	q := a.db.Model(&database.Message{}).
		Where("line = ? AND peer = ? AND direction = ? AND body = ? AND created_at > ?", line, peer, database.In, body, a.now().Add(-10*time.Minute))
	if viaSIP {
		q = q.Where("sip_call_id != ''")
	} else {
		q = q.Where("voipms_id != ''")
	}
	var n int64
	q.Count(&n)
	return n > 0
}

type hookMessage struct {
	From, To, Message, ID string
	Media                 []string
}

// parseHook reads VoIP.ms's URL callback (GET with the placeholders above;
// VoIP.ms's own template separates them with ';') or a POSTed form/JSON.
func parseHook(r *http.Request) (hookMessage, error) {
	var in hookMessage
	if r.Method == http.MethodPost && strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		var j struct {
			Data struct {
				Payload struct {
					ID   any `json:"id"`
					From struct {
						PhoneNumber string `json:"phone_number"`
					} `json:"from"`
					To []struct {
						PhoneNumber string `json:"phone_number"`
					} `json:"to"`
					Text  string `json:"text"`
					Media []struct {
						URL string `json:"url"`
					} `json:"media"`
				} `json:"payload"`
			} `json:"data"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&j); err != nil {
			return in, fmt.Errorf("bad json: %w", err)
		}
		p := j.Data.Payload
		in.From, in.Message = p.From.PhoneNumber, p.Text
		if p.ID != nil {
			in.ID = fmt.Sprint(p.ID)
		}
		if len(p.To) > 0 {
			in.To = p.To[0].PhoneNumber
		}
		for _, m := range p.Media {
			in.Media = append(in.Media, m.URL)
		}
	} else {
		q, err := url.ParseQuery(strings.ReplaceAll(r.URL.RawQuery, ";", "&"))
		if err != nil {
			return in, err
		}
		if r.Method == http.MethodPost {
			_ = r.ParseForm()
			for k, v := range r.PostForm {
				q[k] = v
			}
		}
		in.From, in.To, in.Message, in.ID = q.Get("from"), q.Get("to"), q.Get("message"), q.Get("id")
		for _, u := range strings.FieldsFunc(q.Get("media"), func(r rune) bool { return r == ',' || r == ' ' }) {
			in.Media = append(in.Media, u)
		}
	}
	if in.From == "" {
		return in, errors.New("no from number")
	}
	if in.Message == "" && len(in.Media) == 0 {
		return in, errors.New("empty message")
	}
	if len(in.Media) > voipms.MaxMedia*2 {
		in.Media = in.Media[:voipms.MaxMedia*2]
	}
	return in, nil
}

// download fetches one attachment from VoIP.ms and stores it. Only VoIP.ms's
// own HTTPS URLs are fetched, so a leaked webhook secret can't make the
// server request arbitrary addresses.
func (a *API) download(raw, messageID string, pos int) (*database.Media, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || !(u.Hostname() == "voip.ms" || strings.HasSuffix(u.Hostname(), ".voip.ms")) {
		return nil, errors.New("not a voip.ms https URL")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("download: %s", res.Status)
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, maxDownload+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxDownload {
		return nil, errors.New("attachment too big")
	}
	ct := res.Header.Get("Content-Type")
	if !allowedMedia(ct) {
		ct = http.DetectContentType(data)
	}
	if !allowedMedia(ct) {
		return nil, fmt.Errorf("unsupported attachment type %q", ct)
	}
	return a.storeMedia(messageID, pos, ct, data)
}

func allowedMedia(ct string) bool {
	ct = strings.ToLower(strings.TrimSpace(strings.Split(ct, ";")[0]))
	return strings.HasPrefix(ct, "image/") || strings.HasPrefix(ct, "audio/") || strings.HasPrefix(ct, "video/")
}

func (a *API) storeMedia(messageID string, pos int, ct string, data []byte) (*database.Media, error) {
	if err := os.MkdirAll(a.mediaDir(), 0o700); err != nil {
		return nil, err
	}
	md := database.Media{ID: database.NewID(), MessageID: messageID, ContentType: strings.Split(ct, ";")[0], Size: int64(len(data)), Position: pos}
	if err := os.WriteFile(filepath.Join(a.mediaDir(), md.ID), data, 0o600); err != nil {
		return nil, err
	}
	if err := a.db.Create(&md).Error; err != nil {
		_ = os.Remove(filepath.Join(a.mediaDir(), md.ID))
		return nil, err
	}
	return &md, nil
}

// mediaFile serves an attachment. <img> can't send a header, so the token
// may come as ?token= instead.
func (a *API) mediaFile(c *gin.Context) {
	tok := bearer(c.Request)
	if tok == "" {
		tok = c.Query("token")
	}
	if !a.validSession(tok) {
		abort(c, http.StatusUnauthorized, "sign in again")
		return
	}
	md, err := database.First[database.Media](a.db.Where("id = ?", c.Param("id")))
	if err != nil || md == nil {
		abort(c, http.StatusNotFound, "not found")
		return
	}
	c.Header("Content-Type", md.ContentType)
	c.Header("Cache-Control", "private, max-age=31536000, immutable")
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Content-Security-Policy", "default-src 'none'")
	c.File(filepath.Join(a.mediaDir(), md.ID))
}

type attachment struct {
	Type string `json:"type"`
	Data string `json:"data"` // base64
}

func decodeAttachments(list []attachment) ([][]byte, []string, error) {
	if len(list) > voipms.MaxMedia {
		return nil, nil, fmt.Errorf("at most %d pictures per message", voipms.MaxMedia)
	}
	var data [][]byte
	var types []string
	for _, at := range list {
		if !allowedMedia(at.Type) {
			return nil, nil, fmt.Errorf("can't send %q", at.Type)
		}
		b, err := base64.StdEncoding.DecodeString(at.Data)
		if err != nil {
			return nil, nil, errors.New("attachment isn't base64")
		}
		if len(b) > voipms.MaxMediaSize {
			return nil, nil, fmt.Errorf("each attachment must be under %d KB", voipms.MaxMediaSize/1024)
		}
		data, types = append(data, b), append(types, at.Type)
	}
	return data, types, nil
}

// redactURL keeps a media URL's host and path out of logs' query strings.
func redactURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return "(bad url)"
	}
	return u.Scheme + "://" + u.Host + u.Path
}
