package api

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"main/database"
	"main/phone"
	"main/voip"
)

// PhoneLine is one of our numbers: a VoIP.ms sub account with its own SIP
// registration. Texts and calls are tagged with the line's ID, its DID in
// E.164.
type PhoneLine struct {
	ID   string
	Name string
	SIP  Line
}

// lineInfo is a line as the app sees it: GET /v1/status, GET /v1/lines and
// the WebSocket's status event.
type lineInfo struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	voip.State
}

func (a *API) lineInfos() []lineInfo {
	out := make([]lineInfo, 0, len(a.lines))
	for _, l := range a.lines {
		out = append(out, lineInfo{ID: l.ID, Name: l.Name, State: l.SIP.State()})
	}
	return out
}

// lineByID finds one of our lines by its number, in any format phone.Normalize
// takes. Empty means the first line.
func (a *API) lineByID(id string) *PhoneLine {
	if len(a.lines) == 0 {
		return nil
	}
	if strings.TrimSpace(id) == "" {
		return a.lines[0]
	}
	n, ok := phone.Normalize(id)
	if !ok {
		return nil
	}
	for _, l := range a.lines {
		if l.ID == n {
			return l
		}
	}
	return nil
}

// lineParam is the ?line= of a request (default: the first line).
func (a *API) lineParam(c *gin.Context) (*PhoneLine, bool) {
	return a.lineFrom(c, c.Query("line"))
}

func (a *API) lineFrom(c *gin.Context, id string) (*PhoneLine, bool) {
	l := a.lineByID(id)
	if l == nil {
		if len(a.lines) == 0 {
			abort(c, http.StatusServiceUnavailable, "no lines are set up on the server (SIPPYCUP_SIP_USER, …)")
		} else {
			abort(c, http.StatusBadRequest, "that isn't one of our numbers")
		}
		return nil, false
	}
	return l, true
}

func (a *API) listLines(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"lines": a.lineInfos()})
}

// LineStateChanged pushes every line's registration state to the apps.
func (a *API) LineStateChanged() {
	a.hub.send(gin.H{"type": "status", "lines": a.lineInfos()})
}

// AdoptOldRows gives texts and calls from before lines existed (no line) to
// the first line.
func (a *API) AdoptOldRows() {
	if len(a.lines) == 0 {
		return
	}
	id := a.lines[0].ID
	for _, m := range []any{&database.Message{}, &database.Call{}} {
		if err := a.db.Model(m).Where("line = ''").Update("line", id).Error; err != nil {
			a.log.Error("adopt old rows", "error", err)
		}
	}
}
