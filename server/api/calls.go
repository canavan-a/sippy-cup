package api

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/pion/turn/v5"

	"main/database"
	"main/media"
	"main/phone"
	"main/voip"
)

// Calls, as the app sees them. Every open app hears about every call over
// the WebSocket ({"type":"call","call":{…}}); a ringing call rings all of
// them, and the first to answer takes it.
//
// Audio: the app makes a WebRTC offer (its microphone, PCMU) and posts it;
// the server answers it right away (no trickle ICE) and joins that leg to
// the SIP call's RTP.
//
//	POST /v1/calls                  {to, sdp, line} → {call, sdp}  place a call (line: which of our numbers; default the first)
//	POST /v1/calls/:id/answer       {sdp}       → {call, sdp}  pick up
//	POST /v1/calls/:id/reconnect    {sdp}       → {sdp}        same call, new network (an ICE restart offer)
//	POST /v1/calls/:id/hangup                                  decline / cancel / hang up
//	POST /v1/calls/:id/dtmf         {key}
//	POST /v1/calls/:id/record       {on}                       record it, or stop (recordings.go)
//	GET  /v1/rtc                    → {iceServers}

type liveCall struct {
	mu     sync.Mutex
	line   *PhoneLine
	rec    database.Call
	sip    *voip.Call
	bridge *media.Bridge
	taken  bool // an app answered (or is answering) it
	start  sync.Once

	recMu     sync.Mutex // held while a recording starts or stops
	recorder  *media.Recorder
	recording database.Recording
	over      bool // no more recordings
}

func (a *API) live(id string) *liveCall {
	a.callsMu.Lock()
	defer a.callsMu.Unlock()
	return a.liveCalls[id]
}

func (a *API) addLive(lc *liveCall) {
	a.callsMu.Lock()
	a.liveCalls[lc.rec.ID] = lc
	a.callsMu.Unlock()
}

func (a *API) publishCall(lc *liveCall) database.Call {
	lc.mu.Lock()
	rec := lc.rec
	lc.mu.Unlock()
	a.hub.send(gin.H{"type": "call", "call": rec})
	return rec
}

func (a *API) saveCall(lc *liveCall, fields map[string]any) {
	lc.mu.Lock()
	id := lc.rec.ID
	lc.mu.Unlock()
	if err := a.db.Model(&database.Call{}).Where("id = ?", id).Updates(fields).Error; err != nil {
		a.log.Error("save call", "error", err)
	}
}

// CallRinging is a SIP line's OnCall: an inbound call to that number. With
// no app connected it's turned away at once (to the DID's failover) and
// logged as missed.
func (a *API) CallRinging(line *PhoneLine, c *voip.Call) bool {
	now := a.now()
	rec := database.Call{ID: c.ID, Line: line.ID, Direction: database.In, Peer: c.Peer, Status: database.CallRinging, StartedAt: now}
	if a.hub.size() == 0 || a.Media == nil {
		rec.Status, rec.EndedAt, rec.Reason = database.CallMissed, &now, "no app was open"
		if err := a.db.Create(&rec).Error; err != nil {
			a.log.Error("save call", "error", err)
		}
		a.hub.send(gin.H{"type": "call", "call": rec})
		return false
	}
	if _, err := media.ParseSIPDescription(c.RemoteSDP); err != nil {
		a.log.Warn("inbound call without usable audio", "from", c.Peer, "error", err)
	}
	if err := a.db.Create(&rec).Error; err != nil {
		a.log.Error("save call", "error", err)
	}
	lc := &liveCall{rec: rec, sip: c, line: line}
	a.addLive(lc)
	a.publishCall(lc)
	go a.followCall(lc)
	return true
}

// followCall waits for the SIP side to end and logs how it went.
func (a *API) followCall(lc *liveCall) {
	<-lc.sip.Done()
	now := a.now()
	lc.mu.Lock()
	answered := lc.rec.AnsweredAt != nil
	status := database.CallDone
	switch {
	case answered:
	case lc.rec.Direction == database.Out:
		status = database.CallFailed
	case lc.sip.Reason() == "declined":
		status = database.CallDeclined
	default:
		status = database.CallMissed
	}
	reason := lc.sip.Reason()
	if status == database.CallFailed && reason == "cancelled" {
		status = database.CallDone // we hung up before they answered
	}
	lc.rec.Status, lc.rec.EndedAt, lc.rec.Reason = status, &now, reason
	b := lc.bridge
	lc.mu.Unlock()
	if b != nil {
		b.Close()
	}
	a.endRecording(lc)
	a.saveCall(lc, map[string]any{"status": status, "ended_at": now, "reason": reason})
	a.callsMu.Lock()
	delete(a.liveCalls, lc.rec.ID)
	a.callsMu.Unlock()
	a.publishCall(lc)
	a.log.Info("call ended", "line", lc.rec.Line, "peer", lc.rec.Peer, "direction", lc.rec.Direction, "status", status, "reason", reason)
}

func (a *API) markActive(lc *liveCall) {
	now := a.now()
	lc.mu.Lock()
	if lc.rec.AnsweredAt != nil {
		lc.mu.Unlock()
		return
	}
	lc.rec.Status, lc.rec.AnsweredAt = database.CallActive, &now
	lc.mu.Unlock()
	a.saveCall(lc, map[string]any{"status": database.CallActive, "answered_at": now})
	a.publishCall(lc)
}

type sdpBody struct {
	To   string `json:"to"`
	SDP  string `json:"sdp"`
	Line string `json:"line"`
}

func (a *API) newBridge(c *gin.Context, offer string, secure bool) (*media.Bridge, string, bool) {
	if a.Media == nil {
		abort(c, http.StatusServiceUnavailable, "calls aren't set up on the server")
		return nil, "", false
	}
	if offer == "" {
		abort(c, http.StatusBadRequest, "no WebRTC offer")
		return nil, "", false
	}
	b, err := a.Media.NewBridge()
	if err != nil {
		a.log.Error("media bridge", "error", err)
		abort(c, http.StatusServiceUnavailable, "couldn't open audio for the call")
		return nil, "", false
	}
	if secure {
		if err := b.UseSRTP(); err != nil {
			b.Close()
			a.log.Error("srtp", "error", err)
			abort(c, http.StatusServiceUnavailable, "couldn't set up encrypted audio")
			return nil, "", false
		}
	}
	answer, err := b.AnswerApp(offer)
	if err != nil {
		b.Close()
		abort(c, http.StatusBadRequest, err.Error())
		return nil, "", false
	}
	return b, answer, true
}

// answerCall picks up a ringing inbound call for the app that asked.
func (a *API) answerCall(c *gin.Context) {
	var body sdpBody
	if err := c.ShouldBindJSON(&body); err != nil {
		abort(c, http.StatusBadRequest, "bad json")
		return
	}
	lc := a.live(c.Param("id"))
	if lc == nil || lc.rec.Direction != database.In {
		abort(c, http.StatusNotFound, "that call is over")
		return
	}
	lc.mu.Lock()
	if lc.taken {
		lc.mu.Unlock()
		abort(c, http.StatusConflict, "answered on another device")
		return
	}
	lc.taken = true
	lc.mu.Unlock()
	release := func() {
		lc.mu.Lock()
		lc.taken = false
		lc.mu.Unlock()
	}

	if _, err := media.ParseSIPDescription(lc.sip.RemoteSDP); err != nil {
		release()
		abort(c, http.StatusBadGateway, err.Error())
		return
	}
	b, answer, ok := a.newBridge(c, body.SDP, lc.line.SIP.SecureMedia())
	if !ok {
		release()
		return
	}
	if err := b.SetSIPRemote(lc.sip.RemoteSDP); err != nil {
		b.Close()
		release()
		abort(c, http.StatusBadGateway, err.Error())
		return
	}
	b.Start()
	b.OnFailed = func() { lc.sip.Hangup() }
	lc.mu.Lock()
	lc.bridge = b
	lc.mu.Unlock()

	// The app gets its answer now and starts ICE while the SIP 200 OK goes
	// out; the ACK can take a moment.
	c.JSON(http.StatusOK, gin.H{"call": lc.rec, "sdp": answer})
	go func() {
		if err := lc.sip.Answer(b.SIPDescription(lc.line.SIP.MediaIP())); err != nil {
			a.log.Warn("answer failed", "error", err)
			lc.sip.Hangup()
			return
		}
		b.Answered()
		a.markActive(lc)
	}()
}

// dial places an outbound call from the app.
func (a *API) dial(c *gin.Context) {
	var body sdpBody
	if err := c.ShouldBindJSON(&body); err != nil {
		abort(c, http.StatusBadRequest, "bad json")
		return
	}
	to, ok := phone.Normalize(body.To)
	if !ok {
		abort(c, http.StatusBadRequest, "that isn't a US or Canadian number")
		return
	}
	line, ok := a.lineFrom(c, body.Line)
	if !ok {
		return
	}
	if line.SIP.State().Status != "registered" {
		abort(c, http.StatusServiceUnavailable, "that line isn't registered with VoIP.ms")
		return
	}
	b, answer, ok := a.newBridge(c, body.SDP, line.SIP.SecureMedia())
	if !ok {
		return
	}
	lc := &liveCall{bridge: b, line: line}
	startMedia := func(sdp []byte) {
		if err := b.SetSIPRemote(sdp); err != nil {
			a.log.Warn("call audio", "error", err)
			return
		}
		lc.start.Do(b.Start)
	}
	call, err := line.SIP.Dial(to, b.SIPDescription(line.SIP.MediaIP()), func(sc *voip.Call) {
		sc.OnEarly = startMedia
		// Play a ringback ourselves until there's one to hear from their
		// end, or they answer.
		sc.OnRinging = b.Ringback
		sc.OnAnswered = func(sdp []byte) {
			b.Answered()
			startMedia(sdp)
			a.markActive(lc)
		}
	})
	if err != nil {
		b.Close()
		abort(c, http.StatusServiceUnavailable, err.Error())
		return
	}
	b.OnFailed = func() { call.Hangup() }
	lc.mu.Lock()
	lc.sip = call
	lc.rec = database.Call{ID: call.ID, Line: line.ID, Direction: database.Out, Peer: to, Status: database.CallDialing, StartedAt: a.now()}
	lc.mu.Unlock()
	if err := a.db.Create(&lc.rec).Error; err != nil {
		a.log.Error("save call", "error", err)
	}
	a.addLive(lc)
	rec := a.publishCall(lc)
	go a.followCall(lc)
	c.JSON(http.StatusOK, gin.H{"call": rec, "sdp": answer})
}

func (a *API) hangupCall(c *gin.Context) {
	lc := a.live(c.Param("id"))
	if lc == nil {
		c.JSON(http.StatusOK, gin.H{"ok": true}) // already over
		return
	}
	go lc.sip.Hangup()
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// reconnectCall gives a call's app a new path for its audio, after a network
// change. The other side never notices more than the gap.
func (a *API) reconnectCall(c *gin.Context) {
	var body sdpBody
	if err := c.ShouldBindJSON(&body); err != nil || body.SDP == "" {
		abort(c, http.StatusBadRequest, "no WebRTC offer")
		return
	}
	lc := a.live(c.Param("id"))
	if lc == nil {
		abort(c, http.StatusNotFound, "that call is over")
		return
	}
	lc.mu.Lock()
	b := lc.bridge
	lc.mu.Unlock()
	if b == nil {
		abort(c, http.StatusConflict, "that call hasn't been answered")
		return
	}
	answer, err := b.Reconnect(body.SDP)
	if err != nil {
		abort(c, http.StatusBadRequest, err.Error())
		return
	}
	c.JSON(http.StatusOK, gin.H{"sdp": answer})
}

// callQuality logs how a call's audio was at the app's end, next to the
// "call audio" line with the server's own counts. The call may be over.
func (a *API) callQuality(c *gin.Context) {
	var q struct {
		RTT       float64 `json:"rttMs"`
		Buffer    float64 `json:"bufferMs"`
		Jitter    float64 `json:"jitterMs"`
		Received  float64 `json:"received"`
		Lost      float64 `json:"lost"`
		Concealed float64 `json:"concealedPct"`
		// Timeline is what happened when, in the app's words: networks,
		// drops, and the buffer as it went.
		Timeline string `json:"timeline"`
	}
	if err := c.ShouldBindJSON(&q); err != nil {
		abort(c, http.StatusBadRequest, "bad json")
		return
	}
	if len(q.Timeline) > 4000 {
		q.Timeline = q.Timeline[:4000]
	}
	var rec database.Call
	if err := a.db.First(&rec, "id = ?", c.Param("id")).Error; err != nil {
		abort(c, http.StatusNotFound, "no such call")
		return
	}
	a.log.Info("call audio at the app", "call", rec.ID, "rttMs", q.RTT, "bufferMs", q.Buffer, "jitterMs", q.Jitter, "received", q.Received, "lost", q.Lost, "concealedPct", q.Concealed, "timeline", q.Timeline)
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (a *API) dtmf(c *gin.Context) {
	var body struct {
		Key string `json:"key"`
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
	lc.mu.Lock()
	b := lc.bridge
	lc.mu.Unlock()
	if b == nil {
		abort(c, http.StatusConflict, "the call isn't connected")
		return
	}
	if err := b.SendDTMF(body.Key); err != nil {
		abort(c, http.StatusBadRequest, err.Error())
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// rtc is the ICE servers the app's WebRTC should use.
// turnTTL is how long a TURN login from /v1/rtc works. The app fetches one
// for each call, and a relay keeps using it for the whole call, so it has
// to outlast the longest call.
const turnTTL = 12 * time.Hour

func (a *API) rtc(c *gin.Context) {
	servers := []gin.H{}
	m := a.cfg.Media
	if len(m.STUN) > 0 {
		servers = append(servers, gin.H{"urls": m.STUN})
	}
	// Our TURN relay, over TLS only: a fresh login every time, signed with
	// the relay's secret, so only a signed-in app (this route needs a
	// session) can relay, and only for a while. The username is opaque.
	if t := m.TURN; t.On() {
		id := make([]byte, 12)
		if _, err := rand.Read(id); err != nil {
			abort(c, http.StatusInternalServerError, "server error")
			return
		}
		user, pass, err := turn.GenerateLongTermTURNRESTCredentials(t.Secret, hex.EncodeToString(id), turnTTL)
		if err != nil {
			abort(c, http.StatusInternalServerError, "server error")
			return
		}
		url := fmt.Sprintf("turns:%s:%d?transport=tcp", t.Host, t.Port)
		servers = append(servers, gin.H{"urls": []string{url}, "username": user, "credential": pass})
	}
	c.JSON(http.StatusOK, gin.H{"iceServers": servers, "calls": a.Media != nil})
}

// calls is the call log, newest first: every line's, or one's with ?line=.
func (a *API) calls(c *gin.Context) {
	q := a.db
	if c.Query("line") != "" {
		l, ok := a.lineParam(c)
		if !ok {
			return
		}
		q = q.Where("line = ?", l.ID)
	}
	var list []database.Call
	if err := q.Order("started_at DESC").Limit(200).Find(&list).Error; err != nil {
		abort(c, http.StatusInternalServerError, "server error")
		return
	}
	c.JSON(http.StatusOK, gin.H{"calls": list})
}

// HangupAll ends every call (server shutting down).
func (a *API) HangupAll() {
	a.callsMu.Lock()
	list := make([]*liveCall, 0, len(a.liveCalls))
	for _, lc := range a.liveCalls {
		list = append(list, lc)
	}
	a.callsMu.Unlock()
	var wg sync.WaitGroup
	for _, lc := range list {
		wg.Add(1)
		go func() { defer wg.Done(); lc.sip.Hangup() }()
	}
	wg.Wait()
}

// EndStaleCalls closes out calls left open by a crash or restart.
func (a *API) EndStaleCalls() {
	now := a.now()
	a.db.Model(&database.Call{}).Where("status IN ?", []string{database.CallRinging, database.CallDialing, database.CallActive}).
		Updates(map[string]any{"status": database.CallDone, "ended_at": now, "reason": "server restarted"})
}
