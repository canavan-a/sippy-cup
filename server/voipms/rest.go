// Package voipms is the bit of VoIP.ms's account REST API we use: sending
// MMS, which SIP can't carry. (Inbound MMS comes by the DID's webhook; see
// api/hook.go.)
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
	"strings"
	"time"

	"main/phone"
)

const Endpoint = "https://voip.ms/api/v1/rest.php"

// MaxMedia is how many attachments one MMS takes, and MaxMediaSize the
// largest each can be (VoIP.ms: 1300 KB).
const (
	MaxMedia     = 3
	MaxMediaSize = 1300 * 1024
)

// Client is the account's API: one for every DID on the account.
type Client struct {
	User, Password string
	Endpoint       string
	HTTP           *http.Client
}

func New(user, password string) *Client {
	return &Client{User: user, Password: password, Endpoint: Endpoint, HTTP: &http.Client{Timeout: 60 * time.Second}}
}

// SendMMS sends a text with up to three attachments from one of the
// account's DIDs to a NANP number (both E.164).
func (c *Client) SendMMS(ctx context.Context, from, to, message string, media [][]byte) (string, error) {
	if c == nil || c.User == "" || c.Password == "" {
		return "", errors.New("picture messages need the VoIP.ms API set up on the server (SIPPYCUP_API_USER and SIPPYCUP_API_PASSWORD)")
	}
	if len(media) > MaxMedia {
		return "", fmt.Errorf("at most %d attachments", MaxMedia)
	}
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	fields := [][2]string{
		{"api_username", c.User},
		{"api_password", c.Password},
		{"method", "sendMMS"},
		{"did", strings.TrimPrefix(phone.Dial(from), "1")},
		{"dst", strings.TrimPrefix(phone.Dial(to), "1")},
	}
	if message != "" {
		fields = append(fields, [2]string{"message", message})
	}
	for i, m := range media {
		fields = append(fields, [2]string{fmt.Sprintf("media%d", i+1), base64.StdEncoding.EncodeToString(m)})
	}
	for _, f := range fields {
		_ = w.WriteField(f[0], f[1])
	}
	_ = w.Close()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.Endpoint, &body)
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", w.FormDataContentType())
	res, err := c.HTTP.Do(req)
	if err != nil {
		return "", fmt.Errorf("VoIP.ms API: %w", err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 64*1024))
	var out struct {
		Status string          `json:"status"`
		MMS    json.RawMessage `json:"mms"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return "", fmt.Errorf("VoIP.ms API answered %s", res.Status)
	}
	if out.Status != "success" {
		return "", apiError(out.Status)
	}
	return strings.Trim(string(out.MMS), `"`), nil
}

// apiError turns VoIP.ms's status codes into something to act on.
func apiError(status string) error {
	switch status {
	case "ip_not_enabled":
		return errors.New("VoIP.ms API: this server's IP isn't on the API allow list (portal: Main Menu → SOAP and REST/JSON API)")
	case "invalid_credentials", "missing_credentials":
		return errors.New("VoIP.ms API: wrong API username or password (the username is the account email; the password is the API one)")
	case "api_not_enabled":
		return errors.New("VoIP.ms API isn't enabled on the account (portal: Main Menu → SOAP and REST/JSON API)")
	case "sms_toolong", "message_toolong":
		return errors.New("VoIP.ms: the message is too long")
	case "invalid_did", "sms_failed", "mms_failed":
		return fmt.Errorf("VoIP.ms couldn't send it (%s): is MMS enabled on the DID?", status)
	case "limit_reached":
		return errors.New("VoIP.ms: daily message limit reached")
	}
	return fmt.Errorf("VoIP.ms API: %s", status)
}
