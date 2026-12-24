package media

import (
	"math"
	"time"

	"github.com/pion/rtp"
)

// Ringback plays the North American ringback tone (440 + 480 Hz, two
// seconds on, four off) to the app, for a call that's ringing at the far
// end with no audio of its own (a 180 without early media). It stops at
// the first audio from VoIP.ms (early media or the answer), at
// StopRingback, or when the bridge closes.
func (b *Bridge) Ringback() {
	b.mu.Lock()
	if b.ringStop != nil || b.closed {
		b.mu.Unlock()
		return
	}
	stop := make(chan struct{})
	b.ringStop = stop
	b.mu.Unlock()
	go func() {
		seq := uint16(randUint32())
		ts := randUint32()
		ssrc := randUint32()
		tick := time.NewTicker(20 * time.Millisecond)
		defer tick.Stop()
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			case <-tick.C:
			}
			if b.fromVoIPms.Load() > 0 { // their own audio has taken over
				b.StopRingback()
				return
			}
			b.mu.Lock()
			out := b.out
			b.mu.Unlock()
			if out == nil {
				continue // the app's leg isn't set up yet
			}
			k := i % ringCycle
			payload := silence[:]
			if k < len(ringTone) {
				payload = ringTone[k][:]
			}
			_ = out.WriteRTP(&rtp.Packet{
				Header:  rtp.Header{Version: 2, PayloadType: pcmu, SequenceNumber: seq, Timestamp: ts, SSRC: ssrc, Marker: k == 0},
				Payload: payload,
			})
			seq++
			ts += frame
		}
	}()
}

// StopRingback stops the ringback, if it's playing.
func (b *Bridge) StopRingback() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.ringStop != nil {
		select {
		case <-b.ringStop:
		default:
			close(b.ringStop)
		}
	}
}

// ringCycle is one six-second ring cadence, in 20 ms frames; ringTone is
// its first two seconds, the tone itself, as µ-law frames.
const ringCycle = 300

var ringTone = func() (frames [100][frame]byte) {
	for f := range frames {
		for i := range frames[f] {
			t := float64(f*frame+i) / 8000
			// Each tone at about -16 dBm0 together, as the network plays it;
			// a short ramp at either end so it doesn't click.
			v := 0.1 * (math.Sin(2*math.Pi*440*t) + math.Sin(2*math.Pi*480*t))
			if edge := math.Min(t, 2-t); edge < 0.01 {
				v *= edge / 0.01
			}
			frames[f][i] = linearToULaw(int16(v * 32767))
		}
	}
	return
}()

// linearToULaw is G.711 µ-law encoding of one 16-bit sample.
func linearToULaw(s int16) byte {
	const bias, clip = 0x84, 32635
	x := int(s)
	sign := 0
	if x < 0 {
		x, sign = -x, 0x80
	}
	if x > clip {
		x = clip
	}
	x += bias
	exp := 7
	for mask := 0x4000; x&mask == 0 && exp > 0; mask >>= 1 {
		exp--
	}
	mant := (x >> (exp + 3)) & 0x0F
	return ^byte(sign | exp<<4 | mant)
}
