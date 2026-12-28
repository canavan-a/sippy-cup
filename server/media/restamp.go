package media

import (
	"time"

	"github.com/pion/rtp"
)

// restamper numbers packets from changing sources (the app, a ringback, early
// media, the answered call) as one unbroken stream. Within a source the
// spacing is kept exactly, so the far end's jitter buffer sees what really
// happened on the way: a gap where a packet was lost, and a packet that came
// late in its own place rather than as new audio.
type restamper struct {
	seq uint16 // the newest sent
	ts  uint32

	started bool
	at      time.Time // when the newest went out
	ssrc    uint32
	inSeq   uint16 // the newest received
	inTS    uint32
	barrier bool // something was spliced in after the newest: nothing may go before it

	lost, late int64 // of the packets received, for the log
}

// maxLeap is how far (in samples) a source's clock may jump before it counts
// as a new one: a second.
const maxLeap = 8000

// next gives p's place in the stream. ok is false for a packet that has to be
// dropped: a repeat, or one too late to fit in.
func (r *restamper) next(p *rtp.Header, now time.Time) (seq uint16, ts uint32, ok bool) {
	passed := uint32(max(now.Sub(r.at), 0).Milliseconds() * 8)
	dts := int64(int32(p.Timestamp - r.inTS))
	if !r.started || p.SSRC != r.ssrc || dts < -maxLeap || dts > int64(passed)+maxLeap {
		// A new source: carry on from the newest, by the time that has passed.
		if r.at.IsZero() {
			passed = frame
		}
		r.seq++
		r.ts += max(passed/frame*frame, frame)
		r.started, r.ssrc = true, p.SSRC
	} else {
		dseq := int16(p.SequenceNumber - r.inSeq)
		if dseq == 0 {
			return 0, 0, false
		}
		if dseq < 0 {
			r.late++
			if r.barrier {
				return 0, 0, false
			}
			if r.lost > 0 {
				r.lost--
			}
			return r.seq + uint16(dseq), r.ts + uint32(int32(dts)), true
		}
		r.lost += int64(dseq) - 1
		r.seq += uint16(dseq)
		r.ts += uint32(int32(dts))
	}
	r.inSeq, r.inTS, r.at, r.barrier = p.SequenceNumber, p.Timestamp, now, false
	return r.seq, r.ts, true
}

// splice makes room for one packet of our own (a DTMF key, a frame of
// silence) after the newest.
func (r *restamper) splice() uint16 {
	r.seq++
	r.barrier = true
	return r.seq
}
