package database

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"time"

	"gorm.io/gorm"
)

type Session struct {
	TokenHash  string `gorm:"primaryKey"`
	PasswordFP string
	UserAgent  string
	CreatedAt  time.Time
	ExpiresAt  time.Time
}

type Message struct {
	ID string `gorm:"primaryKey" json:"id"`
	// Line is our number the text is on (E.164).
	Line      string     `json:"line"`
	Direction string     `json:"direction"`
	Peer      string     `json:"peer"`
	Body      string     `json:"body"`
	Status    string     `json:"status"`
	Error     string     `json:"error,omitempty"`
	SIPCallID string     `gorm:"column:sip_call_id" json:"-"`
	VoIPmsID  string     `gorm:"column:voipms_id" json:"-"`
	CreatedAt time.Time  `json:"createdAt"`
	ReadAt    *time.Time `json:"readAt,omitempty"`

	Media []Media `gorm:"foreignKey:MessageID" json:"media,omitempty"`
}

// Media is one attachment of an MMS. The bytes are a file named ID under
// the data dir's media/ folder.
type Media struct {
	ID          string `gorm:"primaryKey" json:"id"`
	MessageID   string `json:"-"`
	ContentType string `json:"type"`
	Size        int64  `json:"size"`
	Position    int    `json:"-"`
}

func (Media) TableName() string { return "media" }

const (
	In  = "in"
	Out = "out"

	StatusReceived = "received"
	StatusSending  = "sending"
	StatusSent     = "sent"
	StatusFailed   = "failed"

	CallMissed   = "missed"   // inbound, never answered
	CallRinging  = "ringing"  // inbound, ringing the apps
	CallDialing  = "dialing"  // outbound, not answered yet
	CallActive   = "active"   // talking
	CallDone     = "done"     // answered, then ended
	CallDeclined = "declined" // inbound, declined in the app
	CallFailed   = "failed"   // outbound, never connected (busy, no answer, …)
)

type Call struct {
	ID         string     `gorm:"primaryKey" json:"id"`
	Line       string     `json:"line"`
	Direction  string     `json:"direction"`
	Peer       string     `json:"peer"`
	Status     string     `json:"status"`
	StartedAt  time.Time  `json:"startedAt"`
	AnsweredAt *time.Time `json:"answeredAt,omitempty"`
	EndedAt    *time.Time `json:"endedAt,omitempty"`
	Reason     string     `json:"reason,omitempty"`
	// Recording: it's being recorded right now.
	Recording bool `gorm:"-" json:"recording,omitempty"`
}

// First is q.First that returns (nil, nil) when there's no row.
func First[T any](q *gorm.DB) (*T, error) {
	var v T
	err := q.First(&v).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &v, nil
}

// NewID is a random row ID.
func NewID() string { return hex.EncodeToString(random(12)) }

// NewSecret is a bearer token: prefix_ + 32 hex chars (128 bits).
func NewSecret(prefix string) string { return prefix + "_" + hex.EncodeToString(random(16)) }

// HashSecret is how tokens are stored and looked up. They're 128 random
// bits, so a plain hash is enough (no slow KDF needed).
func HashSecret(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

func random(n int) []byte {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return b
}

// Contact is a name we gave a number (E.164).
type Contact struct {
	Number    string    `gorm:"primaryKey" json:"number"`
	Name      string    `json:"name"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// Recording is a call, or part of one, that someone chose to record. The
// audio is a file named ID.wav under the data dir's recordings/ folder.
type Recording struct {
	ID        string    `gorm:"primaryKey" json:"id"`
	CallID    string    `json:"callId"`
	Line      string    `json:"line"`
	Direction string    `json:"direction"`
	Peer      string    `json:"peer"`
	Seconds   int       `json:"seconds"`
	StartedAt time.Time `json:"startedAt"`
	// Done: it has ended and can be played.
	Done bool `json:"-"`
}

// Voicemail is our copy of a message left in a VoIP.ms voicemail box.
type Voicemail struct {
	ID   string `gorm:"primaryKey" json:"id"`
	Line string `json:"line"`
	Key  string `json:"-"`
	// Peer is the caller (E.164), or "anonymous"; Name their caller ID name.
	Peer    string `json:"peer"`
	Name    string `json:"name,omitempty"`
	Seconds int    `json:"seconds"`
	// HasAudio: the recording is here and can be played.
	HasAudio   bool       `json:"hasAudio"`
	ReceivedAt time.Time  `json:"receivedAt"`
	ReadAt     *time.Time `json:"readAt,omitempty"`
	DeletedAt  *time.Time `json:"-"`
}
