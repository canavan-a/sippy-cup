package voipms

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata" // the zone below, on machines without a zone database

	"main/phone"
)

// The voicemail part of the REST API. What it does in practice, beyond its
// docs: a message has no ID, only its folder and a number that changes when
// another one is deleted; asking for a file often answers without the audio
// (ask again); marking as listened fails; and calls can take 20 seconds.

const maxVoicemailResponse = 32 << 20

// ErrNoAudio: VoIP.ms answered without the recording. Asking again helps.
var ErrNoAudio = errors.New("VoIP.ms sent no audio for that message")

// The zone of the API's dates.
var eastern = func() *time.Location {
	l, err := time.LoadLocation("America/New_York")
	if err != nil {
		panic(err) // time/tzdata is built in
	}
	return l
}()

// VoicemailMessage is one message in a box, where it was when listed.
type VoicemailMessage struct {
	Mailbox, Folder, Num string
	Date                 string // as VoIP.ms gives it
	CallerID             string // "Name" <5185550001>
	Duration             string // 00:00:12
	Listened             bool
}

// Key identifies the message for good, unlike its folder and number.
func (m VoicemailMessage) Key() string {
	return strings.Join([]string{m.Mailbox, m.Date, m.CallerID, m.Duration}, "|")
}

// Time is when it was left; ok is false when VoIP.ms gave no time of day.
func (m VoicemailMessage) Time() (time.Time, bool) {
	if t, err := time.ParseInLocation("2006-01-02 15:04:05", m.Date, eastern); err == nil {
		return t.UTC(), true
	}
	if t, err := time.ParseInLocation("2006-01-02", m.Date, eastern); err == nil {
		return t.UTC(), false
	}
	return time.Time{}, false
}

// Caller splits the caller ID into a number (E.164; "anonymous" when there is
// none) and a name.
func (m VoicemailMessage) Caller() (number, name string) {
	raw := strings.TrimSpace(m.CallerID)
	if i := strings.LastIndexByte(raw, '<'); i >= 0 {
		name = strings.TrimSpace(strings.Trim(strings.TrimSpace(raw[:i]), `"`))
		raw = strings.TrimSpace(strings.TrimSuffix(raw[i+1:], ">"))
	}
	if n, ok := phone.Normalize(raw); ok {
		number = n
	} else if strings.ContainsAny(raw, "0123456789") {
		number = raw
	} else {
		number = "anonymous"
	}
	if n, ok := phone.Normalize(name); ok && n == number {
		name = "" // just the number again
	}
	return number, name
}

// Seconds is how long the recording is.
func (m VoicemailMessage) Seconds() int {
	total := 0
	for _, p := range strings.Split(m.Duration, ":") {
		n, err := strconv.Atoi(strings.TrimSpace(p))
		if err != nil {
			return 0
		}
		total = total*60 + n
	}
	return total
}

// VoicemailBoxes finds which boxes the account's numbers send callers to:
// mailbox → the numbers (E.164).
func (c *Client) VoicemailBoxes(ctx context.Context) (map[string][]string, error) {
	var out struct {
		DIDs []map[string]any `json:"dids"`
	}
	if err := c.get(ctx, "getDIDsInfo", nil, &out); err != nil {
		return nil, err
	}
	boxes := map[string][]string{}
	for _, d := range out.DIDs {
		did, ok := phone.Normalize(str(d["did"]))
		if !ok {
			continue
		}
		seen := map[string]bool{}
		for _, k := range []string{"routing", "failover_busy", "failover_unreachable", "failover_noanswer"} {
			if box, ok := strings.CutPrefix(str(d[k]), "vm:"); ok && box != "" && !seen[box] {
				seen[box] = true
				boxes[box] = append(boxes[box], did)
			}
		}
	}
	return boxes, nil
}

// VoicemailMessages lists a box's messages in every folder, by folder and
// number. from and to are always sent: an open-ended list can time out.
func (c *Client) VoicemailMessages(ctx context.Context, mailbox string, from, to time.Time) ([]VoicemailMessage, error) {
	var out struct {
		Messages []map[string]any `json:"messages"`
	}
	err := c.get(ctx, "getVoicemailMessages", map[string]string{
		"mailbox": mailbox, "date_from": from.In(eastern).Format("2006-01-02"), "date_to": to.In(eastern).Format("2006-01-02"),
	}, &out)
	if err != nil {
		return nil, err
	}
	var list []VoicemailMessage
	for _, m := range out.Messages {
		v := VoicemailMessage{
			Mailbox: mailbox, Folder: str(m["folder"]), Num: str(m["message_num"]), Date: str(m["date"]),
			CallerID: str(m["callerid"]), Duration: str(m["duration"]), Listened: str(m["listened"]) == "yes",
		}
		if v.Folder == "" || v.Num == "" || v.Date == "" {
			continue
		}
		list = append(list, v)
	}
	sort.SliceStable(list, func(i, j int) bool {
		if list[i].Folder != list[j].Folder {
			return list[i].Folder < list[j].Folder
		}
		a, _ := strconv.Atoi(list[i].Num)
		b, _ := strconv.Atoi(list[j].Num)
		return a < b
	})
	return list, nil
}

// VoicemailFile is a message's recording: WAV if VoIP.ms gives it, else MP3.
func (c *Client) VoicemailFile(ctx context.Context, m VoicemailMessage) ([]byte, error) {
	// WAV is the recording as it is. VoIP.ms records in GSM, and an MP3 is
	// that squeezed a second time (24 kbps), so it's only for when the WAV
	// won't come: VoIP.ms often answers with no audio, and a retry gets it.
	var data []byte
	err := ErrNoAudio
	for _, format := range []string{"wav", "wav", "wav", "mp3"} {
		if data, err = c.voicemailFile(ctx, m, format); !errors.Is(err, ErrNoAudio) {
			break
		}
	}
	return data, err
}

func (c *Client) voicemailFile(ctx context.Context, m VoicemailMessage, format string) ([]byte, error) {
	var out struct {
		Message json.RawMessage `json:"message"`
	}
	err := c.get(ctx, "getVoicemailMessageFile", map[string]string{
		"mailbox": m.Mailbox, "folder": m.Folder, "message_num": m.Num, "format": format,
	}, &out)
	if err != nil {
		return nil, err
	}
	type file struct {
		Data any `json:"data"` // base64, or false
	}
	var f file
	if json.Unmarshal(out.Message, &f) != nil {
		var fs []file
		if json.Unmarshal(out.Message, &fs) != nil || len(fs) == 0 {
			return nil, ErrNoAudio
		}
		f = fs[0]
	}
	s, _ := f.Data.(string)
	data, err := base64.StdEncoding.DecodeString(strings.NewReplacer("\n", "", "\r", "").Replace(s))
	if err != nil || len(data) == 0 {
		return nil, ErrNoAudio
	}
	return data, nil
}

// DeleteVoicemail deletes one message from its box. m must be freshly listed,
// or its number may be another message's by now.
func (c *Client) DeleteVoicemail(ctx context.Context, m VoicemailMessage) error {
	// Without a folder and number, delMessages empties the whole box.
	if m.Mailbox == "" || m.Folder == "" || m.Num == "" {
		return errors.New("voicemail delete needs a mailbox, folder and number")
	}
	return c.get(ctx, "delMessages", map[string]string{"mailbox": m.Mailbox, "folder": m.Folder, "message_num": m.Num}, nil)
}

// get calls a method and decodes its answer into out. An empty list
// ("no_messages") isn't an error.
func (c *Client) get(ctx context.Context, method string, params map[string]string, out any) error {
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	_ = w.WriteField("api_username", c.User)
	_ = w.WriteField("api_password", c.Password)
	_ = w.WriteField("method", method)
	for k, v := range params {
		_ = w.WriteField(k, v)
	}
	_ = w.Close()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.Endpoint, &body)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", w.FormDataContentType())
	res, err := c.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("VoIP.ms API: %w", err)
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, maxVoicemailResponse))
	if err != nil {
		return fmt.Errorf("VoIP.ms API: %w", err)
	}
	var st struct {
		Status string `json:"status"`
	}
	if err := json.Unmarshal(raw, &st); err != nil {
		return fmt.Errorf("VoIP.ms API answered %s", res.Status)
	}
	switch st.Status {
	case "success":
	case "no_messages":
		return nil
	default:
		return apiError(st.Status)
	}
	if out == nil {
		return nil
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber() // mailboxes are 10-digit numbers
	if err := d.Decode(out); err != nil {
		return fmt.Errorf("VoIP.ms API: %s: %w", method, err)
	}
	return nil
}

// str reads a field VoIP.ms gives as a string or a number, as it likes.
func str(v any) string {
	if v == nil {
		return ""
	}
	return strings.TrimSpace(fmt.Sprint(v))
}
