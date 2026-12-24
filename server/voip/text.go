package voip

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/emiago/sipgo/sip"

	"main/phone"
)

// SegmentLimit is the most characters VoIP.ms takes in one SIP MESSAGE (one
// SMS). Longer texts go out as several.
const SegmentLimit = 160

// MaxTextLength caps one outgoing text (10 segments).
const MaxTextLength = 10 * SegmentLimit

func (l *Line) onMessage(req *sip.Request, tx sip.ServerTransaction) {
	if !l.fromServer(req) {
		l.log.Warn("sip: ignored MESSAGE from a stranger", "source", req.Source())
		l.reply(req, tx, 403, "Forbidden")
		return
	}
	if ct := req.ContentType(); ct != nil && !strings.HasPrefix(strings.ToLower(ct.Value()), "text/plain") {
		// MMS isn't delivered over SIP; anything else we can't show.
		l.log.Warn("sip: MESSAGE with unsupported content type", "type", ct.Value())
		l.reply(req, tx, 415, "Unsupported Media Type")
		return
	}
	body := string(req.Body())
	if !utf8.ValidString(body) {
		l.reply(req, tx, 400, "Bad Request")
		return
	}
	// Acknowledge before storing: VoIP.ms retransmits until it hears back,
	// and a retransmit has the same Call-ID, which storage dedupes on.
	l.reply(req, tx, 200, "OK")
	callID := ""
	if c := req.CallID(); c != nil {
		callID = c.Value()
	}
	if l.OnText != nil {
		l.OnText(callerOf(req), body, callID)
	}
}

// SendText sends body to a NANP number (E.164) as one or more SMS.
func (l *Line) SendText(ctx context.Context, to, body string) error {
	if !l.cfg.On() || l.client == nil {
		return errors.New("SIP isn't set up on the server")
	}
	if l.State().Status != "registered" {
		return errors.New("not registered with VoIP.ms yet")
	}
	for i, part := range Segments(body) {
		req := sip.NewRequest(sip.MESSAGE, l.serverURI(phone.Dial(to)))
		req.AppendHeader(l.from())
		req.AppendHeader(&sip.ToHeader{Address: sip.Uri{Scheme: "sip", User: phone.Dial(to), Host: l.cfg.Server}})
		req.AppendHeader(sip.NewHeader("Content-Type", "text/plain; charset=UTF-8"))
		req.SetBody([]byte(part))
		req.SetDestination(l.dest())
		res, err := l.do(ctx, req)
		if err != nil {
			return partError(i, err)
		}
		if res.StatusCode < 200 || res.StatusCode > 299 {
			return partError(i, statusError(res))
		}
	}
	return nil
}

func partError(i int, err error) error {
	if i == 0 {
		return err
	}
	return fmt.Errorf("only the first %d part(s) went out: %w", i, err)
}

// Segments splits a text into SMS-sized parts, at a space when there's one
// near the end of a part, never inside a character.
func Segments(body string) []string {
	var parts []string
	r := []rune(body)
	for len(r) > SegmentLimit {
		cut := SegmentLimit
		for i := SegmentLimit; i > SegmentLimit*3/4; i-- {
			if r[i] == ' ' || r[i] == '\n' {
				cut = i
				break
			}
		}
		parts = append(parts, strings.TrimRight(string(r[:cut]), " \n"))
		r = []rune(strings.TrimLeft(string(r[cut:]), " \n"))
	}
	if len(parts) == 0 {
		return []string{string(r)}
	}
	if rest := strings.TrimRight(string(r), " \n"); rest != "" {
		parts = append(parts, rest)
	}
	return parts
}
