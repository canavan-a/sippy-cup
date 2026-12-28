package media

import (
	"encoding/binary"
	"errors"
	"io"
	"os"
	"sync"
	"syscall"
	"time"
)

// Recorder writes a call's two sides, mixed, to a WAV file (16-bit mono at
// 8 kHz, which everything plays; about 58 MB an hour). Audio is laid out by
// when it was said, from the packets' timestamps, so a gap stays a gap and
// the two sides stay in step.
type Recorder struct {
	f     *os.File
	start time.Time
	quit  chan struct{}
	done  chan struct{}

	mu      sync.Mutex
	sides   [2]side
	mix     []int32 // samples not written yet, from written on
	written int64
	stopped bool
	err     error
}

type side struct {
	started bool
	ts      uint32 // of the newest packet
	at      int64  // where that packet goes, in samples from the start
}

const (
	sampleRate = 8000
	// holdBack is how long audio waits for the other side, or for a late
	// packet, before it's written.
	holdBack = sampleRate
	// maxDrift is how far a side may be from the clock on the wall before
	// it's put back: after a reconnect, say.
	maxDrift  = sampleRate / 4
	wavHeader = 44
	// minFree is the disk space a recording leaves for everything else.
	minFree = 500 << 20

	fromThem = 0
	fromUs   = 1
)

// ErrDiskFull: there's too little room left to record.
var ErrDiskFull = errors.New("the server's disk is nearly full")

// NewRecorder starts a recording at path, which mustn't exist.
func NewRecorder(path string) (*Recorder, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	fail := func(err error) (*Recorder, error) {
		f.Close()
		_ = os.Remove(path)
		return nil, err
	}
	if low(f) {
		return fail(ErrDiskFull)
	}
	if _, err := f.Write(wavHead(0)); err != nil {
		return fail(err)
	}
	r := &Recorder{f: f, start: time.Now(), quit: make(chan struct{}), done: make(chan struct{})}
	go r.run()
	return r, nil
}

// add takes one packet of a side's audio. It never waits for the disk.
func (r *Recorder) add(who int, ts uint32, ulaw []byte, now time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.stopped {
		return
	}
	clock := r.samples(now)
	s := &r.sides[who]
	at := clock
	if s.started {
		at = s.at + int64(int32(ts-s.ts))
		if d := at - clock; d > maxDrift || d < -maxDrift {
			at = clock
		}
	}
	if !s.started || at > s.at {
		s.started, s.ts, s.at = true, ts, at
	}
	i := at - r.written
	if i < 0 {
		return // too late: that part is on disk
	}
	if need := int(i) + len(ulaw); need > len(r.mix) {
		r.mix = append(r.mix, make([]int32, need-len(r.mix))...)
	}
	for k, b := range ulaw {
		r.mix[int(i)+k] += int32(ulawToLinear[b])
	}
}

func (r *Recorder) samples(now time.Time) int64 {
	return int64(now.Sub(r.start)) * sampleRate / int64(time.Second)
}

// take removes what's ready to be written: everything before upTo.
func (r *Recorder) take(upTo int64) []byte {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := int(upTo - r.written)
	if n <= 0 {
		return nil
	}
	out := make([]byte, 0, 2*n)
	for i := range n {
		var v int32
		if i < len(r.mix) {
			v = min(max(r.mix[i], -32768), 32767)
		}
		out = binary.LittleEndian.AppendUint16(out, uint16(int16(v)))
	}
	r.mix = append(r.mix[:0], r.mix[min(n, len(r.mix)):]...)
	r.written = upTo
	return out
}

func (r *Recorder) run() {
	defer close(r.done)
	t := time.NewTicker(500 * time.Millisecond)
	defer t.Stop()
	for i := 1; ; i++ {
		select {
		case <-r.quit:
			return
		case now := <-t.C:
			_, err := r.f.Write(r.take(r.samples(now) - holdBack))
			if err == nil && i%10 == 0 && low(r.f) {
				err = ErrDiskFull
			}
			if err != nil { // keep what there is
				r.mu.Lock()
				r.stopped, r.err = true, err
				r.mu.Unlock()
				return
			}
		}
	}
}

// Stop ends the recording and gives its length. err is why it's shorter than
// it should be, if it is; what was recorded is good either way.
func (r *Recorder) Stop() (length time.Duration, err error) {
	r.mu.Lock()
	cut := r.stopped
	r.stopped = true
	r.mu.Unlock()
	close(r.quit)
	<-r.done
	err = r.err
	if !cut {
		_, err = r.f.Write(r.take(r.samples(time.Now())))
	}
	r.f.Close()
	length, ferr := FinishRecording(r.f.Name())
	return length, errors.Join(err, ferr)
}

// FinishRecording writes a recording's true length into its header: when it
// ends, or at startup for one the server was stopped in the middle of.
func FinishRecording(path string) (time.Duration, error) {
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return 0, err
	}
	data := (st.Size() - wavHeader) &^ 1
	if data < 0 {
		return 0, io.ErrUnexpectedEOF
	}
	if _, err := f.WriteAt(wavHead(uint32(data)), 0); err != nil {
		return 0, err
	}
	return time.Duration(data/2) * time.Second / sampleRate, f.Close()
}

func wavHead(data uint32) []byte {
	b := make([]byte, 0, wavHeader)
	le := binary.LittleEndian
	b = append(b, "RIFF"...)
	b = le.AppendUint32(b, data+wavHeader-8)
	b = append(b, "WAVEfmt "...)
	b = le.AppendUint32(b, 16)
	b = le.AppendUint16(b, 1) // PCM
	b = le.AppendUint16(b, 1) // mono
	b = le.AppendUint32(b, sampleRate)
	b = le.AppendUint32(b, sampleRate*2)
	b = le.AppendUint16(b, 2)
	b = le.AppendUint16(b, 16)
	b = append(b, "data"...)
	return le.AppendUint32(b, data)
}

// low reports whether f's disk has too little room left.
func low(f *os.File) bool {
	var st syscall.Statfs_t
	return syscall.Fstatfs(int(f.Fd()), &st) == nil && uint64(st.Bavail)*uint64(st.Bsize) < minFree
}

// ulawToLinear is G.711 µ-law decoding.
var ulawToLinear = func() (t [256]int16) {
	for i := range t {
		b := ^byte(i)
		v := (int(b&0x0F)<<3+0x84)<<(b>>4&7) - 0x84
		if b&0x80 != 0 {
			v = -v
		}
		t[i] = int16(v)
	}
	return
}()

// Record starts recording the call to path.
func (b *Bridge) Record(path string) (*Recorder, error) {
	r, err := NewRecorder(path)
	if err != nil {
		return nil, err
	}
	b.mu.Lock()
	b.rec = r
	b.mu.Unlock()
	return r, nil
}
