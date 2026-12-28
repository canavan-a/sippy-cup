package api

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/gin-gonic/gin"

	"main/database"
	"main/voipms"
)

// Voicemail. Callers nobody answers are sent to a VoIP.ms voicemail box (the
// DID's failovers). We look in the boxes every minute and keep our own copy
// of each message with its recording, so the apps never wait for VoIP.ms and
// can mark messages read, which its API can't.

// VoicemailBox is the voicemail part of the VoIP.ms REST API.
type VoicemailBox interface {
	VoicemailBoxes(ctx context.Context) (map[string][]string, error)
	VoicemailMessages(ctx context.Context, mailbox string, from, to time.Time) ([]voipms.VoicemailMessage, error)
	VoicemailFile(ctx context.Context, m voipms.VoicemailMessage) ([]byte, error)
	DeleteVoicemail(ctx context.Context, m voipms.VoicemailMessage) error
}

const (
	voicemailEvery = time.Minute
	// How far back to look: about as long as VoIP.ms keeps things.
	voicemailBack = 365 * 24 * time.Hour
	// After a delete VoIP.ms renumbers the box, and for some seconds may still
	// list the old numbers. Don't act on a number until that has settled.
	voicemailSettle  = 45 * time.Second
	voicemailMaxWait = time.Hour
)

// voicemailSync is the sync loop's own state; only that goroutine touches it.
type voicemailSync struct {
	boxes   map[string]string // mailbox → our line
	boxesAt time.Time
	settled time.Time            // no numbers are used before this
	tries   map[string]int       // voicemail ID → failed tries (download or delete)
	next    map[string]time.Time // voicemail ID → when to try again
}

func (a *API) voicemailDir() string { return filepath.Join(a.cfg.DataDir, "voicemail") }

// RunVoicemail keeps our copy of the voicemail boxes up to date until ctx ends.
func (a *API) RunVoicemail(ctx context.Context) {
	if a.Voicemail == nil {
		return
	}
	s := &voicemailSync{tries: map[string]int{}, next: map[string]time.Time{}}
	last := ""
	for {
		// The same trouble every minute is logged once.
		msg := ""
		if err := a.syncVoicemail(ctx, s); err != nil && ctx.Err() == nil {
			msg = err.Error()
			if msg != last {
				a.log.Warn("voicemail", "error", err)
			}
		}
		last = msg
		select {
		case <-ctx.Done():
			return
		case <-a.voicemailKick:
		case <-time.After(voicemailEvery):
		}
	}
}

func (a *API) syncVoicemail(ctx context.Context, s *voicemailSync) error {
	if s.boxes == nil || a.now().Sub(s.boxesAt) > time.Hour {
		found, err := a.Voicemail.VoicemailBoxes(ctx)
		if err != nil && s.boxes == nil {
			return err
		}
		if err == nil {
			s.boxes, s.boxesAt = map[string]string{}, a.now()
			for box, dids := range found {
				for _, l := range a.lines { // a shared box counts as the first line's
					if slices.Contains(dids, l.ID) {
						s.boxes[box] = l.ID
						break
					}
				}
			}
			if on := len(s.boxes) > 0; a.voicemailOn.Swap(on) != on {
				a.voicemailsChanged()
			}
		}
	}
	var errs []error
	for box, line := range s.boxes {
		if err := a.syncBox(ctx, s, box, line); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func (a *API) syncBox(ctx context.Context, s *voicemailSync, box, line string) error {
	list, err := a.listVoicemail(ctx, box)
	if err != nil {
		return err
	}
	type item struct {
		msg voipms.VoicemailMessage
		row *database.Voicemail
	}
	var items []item
	added := false
	for _, m := range list {
		row, err := database.First[database.Voicemail](a.db.Where("key = ?", m.Key()))
		if err != nil {
			return err
		}
		if row == nil {
			row = a.newVoicemail(line, m)
			if err := a.db.Create(row).Error; err != nil {
				return err
			}
			added = true
			a.log.Info("voicemail received", "line", line, "from", row.Peer, "seconds", row.Seconds)
		}
		items = append(items, item{m, row})
	}
	if added {
		a.voicemailsChanged()
	}
	if a.now().Before(s.settled) {
		return nil
	}

	// Deleted here: delete there too. One at a time, as each renumbers the
	// rest, and the last of a folder first: VoIP.ms often refuses the others.
	for i := len(items) - 1; i >= 0; i-- {
		it := items[i]
		if it.row.DeletedAt == nil || a.now().Before(s.next[it.row.ID]) {
			continue
		}
		err := a.Voicemail.DeleteVoicemail(ctx, it.msg)
		// Even an error (a timeout, say) may have deleted it.
		s.settled = a.now().Add(voicemailSettle)
		if err != nil {
			s.later(a.now(), it.row.ID)
		}
		return err
	}

	for _, it := range items {
		if it.row.HasAudio || it.row.DeletedAt != nil || a.now().Before(s.next[it.row.ID]) {
			continue
		}
		data, err := a.fetchVoicemail(ctx, it.msg)
		if err != nil {
			s.later(a.now(), it.row.ID)
			if errors.Is(err, voipms.ErrNoAudio) {
				continue
			}
			return err
		}
		if err := a.storeVoicemail(it.row.ID, data); err != nil {
			return err
		}
		a.voicemailsChanged()
	}
	return nil
}

// later backs off a message that failed: a minute more each time.
func (s *voicemailSync) later(now time.Time, id string) {
	s.tries[id]++
	s.next[id] = now.Add(min(time.Duration(s.tries[id]-1)*time.Minute, voicemailMaxWait))
}

func (a *API) listVoicemail(ctx context.Context, box string) ([]voipms.VoicemailMessage, error) {
	return a.Voicemail.VoicemailMessages(ctx, box, a.now().Add(-voicemailBack), a.now().Add(24*time.Hour))
}

func (a *API) newVoicemail(line string, m voipms.VoicemailMessage) *database.Voicemail {
	at, exact := m.Time()
	// Only a date: if it's today's, now is closer.
	if now := a.now(); at.IsZero() || !exact && now.Sub(at) < 24*time.Hour {
		at = now
	}
	v := &database.Voicemail{ID: database.NewID(), Line: line, Key: m.Key(), Seconds: m.Seconds(), ReceivedAt: at}
	v.Peer, v.Name = m.Caller()
	if m.Listened { // by phone (*97)
		now := a.now()
		v.ReadAt = &now
	}
	return v
}

// fetchVoicemail downloads a recording, then checks the message is still
// where it was: if the box was renumbered meanwhile, it's someone else's.
func (a *API) fetchVoicemail(ctx context.Context, m voipms.VoicemailMessage) ([]byte, error) {
	data, err := a.Voicemail.VoicemailFile(ctx, m)
	if errors.Is(err, voipms.ErrNoAudio) {
		data, err = a.Voicemail.VoicemailFile(ctx, m)
	}
	if err != nil {
		return nil, err
	}
	list, err := a.listVoicemail(ctx, m.Mailbox)
	if err != nil {
		return nil, err
	}
	for _, x := range list {
		if x.Folder == m.Folder && x.Num == m.Num && x.Key() == m.Key() {
			return data, nil
		}
	}
	return nil, voipms.ErrNoAudio
}

func (a *API) storeVoicemail(id string, data []byte) error {
	if err := os.MkdirAll(a.voicemailDir(), 0o700); err != nil {
		return err
	}
	path := filepath.Join(a.voicemailDir(), id)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return err
	}
	res := a.db.Model(&database.Voicemail{}).Where("id = ? AND deleted_at IS NULL", id).Update("has_audio", true)
	if res.Error != nil || res.RowsAffected == 0 { // deleted while it downloaded
		_ = os.Remove(path)
	}
	return res.Error
}

func (a *API) voicemailList() (gin.H, error) {
	list := []database.Voicemail{}
	err := a.db.Where("deleted_at IS NULL").Order("received_at DESC, id DESC").Limit(500).Find(&list).Error
	// on: a VoIP.ms voicemail box is set up for one of our numbers.
	return gin.H{"on": a.voicemailOn.Load(), "voicemails": list}, err
}

func (a *API) voicemailsChanged() {
	out, err := a.voicemailList()
	if err != nil {
		a.log.Error("list voicemail", "error", err)
		return
	}
	out["type"] = "voicemails"
	a.hub.send(out)
}

func (a *API) listVoicemails(c *gin.Context) {
	out, err := a.voicemailList()
	if err != nil {
		abort(c, http.StatusInternalServerError, "server error")
		return
	}
	c.JSON(http.StatusOK, out)
}

// playerSession checks a request for audio.
func (a *API) playerSession(c *gin.Context) bool {
	tok := bearer(c.Request)
	if tok == "" {
		tok = c.Query("token")
	}
	if !a.validSession(tok) {
		abort(c, http.StatusUnauthorized, "sign in again")
		return false
	}
	return true
}

// voicemailAudio serves a recording. Players can't send a header, so the
// token may come as ?token=, as for pictures.
func (a *API) voicemailAudio(c *gin.Context) {
	if !a.playerSession(c) {
		return
	}
	v, err := database.First[database.Voicemail](a.db.Where("id = ? AND has_audio AND deleted_at IS NULL", c.Param("id")))
	if err != nil || v == nil {
		abort(c, http.StatusNotFound, "not found")
		return
	}
	path := filepath.Join(a.voicemailDir(), v.ID)
	c.Header("Content-Type", voicemailType(path))
	c.Header("Cache-Control", "private, max-age=3600")
	c.Header("X-Content-Type-Options", "nosniff")
	c.File(path)
}

// voicemailType is a stored recording's type: WAV, or MP3 when VoIP.ms
// wouldn't give the WAV (and for those from before it was asked for).
func voicemailType(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return "audio/mpeg"
	}
	defer f.Close()
	var b [4]byte
	if _, err := io.ReadFull(f, b[:]); err == nil && string(b[:]) == "RIFF" {
		return "audio/wav"
	}
	return "audio/mpeg"
}

// readVoicemail marks one read, or unread again with {"read": false}.
func (a *API) readVoicemail(c *gin.Context) {
	b := struct {
		Read bool `json:"read"`
	}{Read: true}
	if err := c.ShouldBindJSON(&b); err != nil {
		abort(c, http.StatusBadRequest, "bad json")
		return
	}
	var at *time.Time
	if b.Read {
		now := a.now()
		at = &now
	}
	a.updateVoicemail(c, map[string]any{"read_at": at})
}

// deleteVoicemail deletes one here at once; the sync loop then deletes it
// from the VoIP.ms box.
func (a *API) deleteVoicemail(c *gin.Context) {
	if !a.updateVoicemail(c, map[string]any{"deleted_at": a.now(), "has_audio": false}) {
		return
	}
	if err := os.Remove(filepath.Join(a.voicemailDir(), filepath.Base(c.Param("id")))); err != nil && !errors.Is(err, os.ErrNotExist) {
		a.log.Warn("delete voicemail audio", "error", err)
	}
	select {
	case a.voicemailKick <- struct{}{}:
	default:
	}
}

func (a *API) updateVoicemail(c *gin.Context, set map[string]any) bool {
	res := a.db.Model(&database.Voicemail{}).Where("id = ? AND deleted_at IS NULL", c.Param("id")).Updates(set)
	if res.Error != nil {
		abort(c, http.StatusInternalServerError, "server error")
		return false
	}
	if res.RowsAffected == 0 {
		abort(c, http.StatusNotFound, "that voicemail is gone")
		return false
	}
	a.voicemailsChanged()
	c.JSON(http.StatusOK, gin.H{"ok": true})
	return true
}
