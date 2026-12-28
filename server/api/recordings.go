package api

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/gin-gonic/gin"

	"main/database"
	"main/media"
)

// Call recordings. Nothing is recorded unless someone on an app asks for it,
// call by call, and every open app shows while it's on. Getting the other
// person's consent is up to whoever records: nothing is announced on the call.
//
//	POST   /v1/calls/:id/record      {on}  → {call}   start or stop
//	GET    /v1/recordings                  → {recordings}
//	GET    /v1/recordings/:id/audio        (WAV; ?token= for players)
//	DELETE /v1/recordings/:id

func (a *API) recordingPath(id string) string {
	return filepath.Join(a.cfg.DataDir, "recordings", filepath.Base(id)+".wav")
}

func (a *API) recordCall(c *gin.Context) {
	var body struct {
		On bool `json:"on"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		abort(c, http.StatusBadRequest, "bad json")
		return
	}
	lc := a.live(c.Param("id"))
	if lc == nil {
		abort(c, http.StatusNotFound, "that call is over")
		return
	}
	lc.recMu.Lock()
	defer lc.recMu.Unlock()
	switch {
	case !body.On:
		a.stopRecording(lc)
	case lc.recorder == nil:
		if code, msg := a.startRecording(lc); code != 0 {
			abort(c, code, msg)
			return
		}
	}
	c.JSON(http.StatusOK, gin.H{"call": a.publishCall(lc)})
}

// startRecording starts one (lc.recMu held); code is 0 if it did.
func (a *API) startRecording(lc *liveCall) (code int, msg string) {
	lc.mu.Lock()
	rec, b := lc.rec, lc.bridge
	lc.mu.Unlock()
	if lc.over {
		return http.StatusNotFound, "that call is over"
	}
	if b == nil || rec.AnsweredAt == nil {
		return http.StatusConflict, "the call hasn't been answered yet"
	}
	r := database.Recording{ID: database.NewID(), CallID: rec.ID, Line: rec.Line, Direction: rec.Direction, Peer: rec.Peer, StartedAt: a.now()}
	path := a.recordingPath(r.ID)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		a.log.Error("record", "error", err)
		return http.StatusInternalServerError, "couldn't record"
	}
	// The row first: a restart then finds the file (FinishRecordings).
	if err := a.db.Create(&r).Error; err != nil {
		a.log.Error("record", "error", err)
		return http.StatusInternalServerError, "couldn't record"
	}
	recorder, err := b.Record(path)
	if err != nil {
		a.db.Delete(&r)
		a.log.Error("record", "error", err)
		if errors.Is(err, media.ErrDiskFull) {
			return http.StatusInsufficientStorage, "couldn't record: " + err.Error()
		}
		return http.StatusInternalServerError, "couldn't record"
	}
	lc.recorder, lc.recording = recorder, r
	a.setRecording(lc, true)
	a.log.Info("recording", "call", rec.ID, "recording", r.ID)
	return 0, ""
}

// stopRecording ends the one under way, if any (lc.recMu held).
func (a *API) stopRecording(lc *liveCall) {
	if lc.recorder == nil {
		return
	}
	length, err := lc.recorder.Stop()
	if err != nil {
		a.log.Error("recording cut short", "recording", lc.recording.ID, "error", err)
	}
	a.recordingDone(lc.recording.ID, length)
	a.log.Info("recorded", "call", lc.recording.CallID, "recording", lc.recording.ID, "seconds", int(length.Seconds()))
	lc.recorder = nil
	a.setRecording(lc, false)
	a.recordingsChanged()
}

// endRecording is stopRecording when the call ends: there won't be another.
func (a *API) endRecording(lc *liveCall) {
	lc.recMu.Lock()
	defer lc.recMu.Unlock()
	lc.over = true
	a.stopRecording(lc)
}

func (a *API) setRecording(lc *liveCall, on bool) {
	lc.mu.Lock()
	lc.rec.Recording = on
	lc.mu.Unlock()
}

func (a *API) recordingDone(id string, length time.Duration) {
	if err := a.db.Model(&database.Recording{}).Where("id = ?", id).
		Updates(map[string]any{"done": true, "seconds": int(length.Round(time.Second).Seconds())}).Error; err != nil {
		a.log.Error("save recording", "error", err)
	}
}

// FinishRecordings makes recordings playable that were under way when the
// server last stopped. Call it at startup.
func (a *API) FinishRecordings() {
	var cut []database.Recording
	if err := a.db.Where("NOT done").Find(&cut).Error; err != nil {
		a.log.Error("finish recordings", "error", err)
		return
	}
	for _, r := range cut {
		length, err := media.FinishRecording(a.recordingPath(r.ID))
		if err != nil {
			a.log.Warn("lost a recording", "recording", r.ID, "error", err)
			a.db.Delete(&r)
			continue
		}
		a.recordingDone(r.ID, length)
	}
}

func (a *API) recordingList() ([]database.Recording, error) {
	list := []database.Recording{}
	err := a.db.Where("done").Order("started_at DESC, id DESC").Limit(500).Find(&list).Error
	return list, err
}

func (a *API) recordingsChanged() {
	list, err := a.recordingList()
	if err != nil {
		a.log.Error("list recordings", "error", err)
		return
	}
	a.hub.send(gin.H{"type": "recordings", "recordings": list})
}

func (a *API) listRecordings(c *gin.Context) {
	list, err := a.recordingList()
	if err != nil {
		abort(c, http.StatusInternalServerError, "server error")
		return
	}
	c.JSON(http.StatusOK, gin.H{"recordings": list})
}

func (a *API) recordingAudio(c *gin.Context) {
	if !a.playerSession(c) {
		return
	}
	r, err := database.First[database.Recording](a.db.Where("id = ? AND done", c.Param("id")))
	if err != nil || r == nil {
		abort(c, http.StatusNotFound, "not found")
		return
	}
	c.Header("Content-Type", "audio/wav")
	c.Header("Cache-Control", "private, no-store")
	c.Header("X-Content-Type-Options", "nosniff")
	c.File(a.recordingPath(r.ID))
}

func (a *API) deleteRecording(c *gin.Context) {
	r, err := database.First[database.Recording](a.db.Where("id = ? AND done", c.Param("id")))
	if err != nil {
		abort(c, http.StatusInternalServerError, "server error")
		return
	}
	if r == nil {
		abort(c, http.StatusNotFound, "that recording is gone")
		return
	}
	// The audio first: if that fails, it's still listed and can be tried again.
	if err := os.Remove(a.recordingPath(r.ID)); err != nil && !errors.Is(err, os.ErrNotExist) {
		a.log.Error("delete recording", "error", err)
		abort(c, http.StatusInternalServerError, "couldn't delete it")
		return
	}
	if err := a.db.Delete(r).Error; err != nil {
		abort(c, http.StatusInternalServerError, "server error")
		return
	}
	a.recordingsChanged()
	c.JSON(http.StatusOK, gin.H{"ok": true})
}
