package media

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func tone(v int16) []byte { return bytes.Repeat([]byte{linearToULaw(v)}, frame) }

func readWAV(t *testing.T, path string) []int16 {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(b[:4]) != "RIFF" || int(binary.LittleEndian.Uint32(b[40:])) != len(b)-wavHeader || int(binary.LittleEndian.Uint32(b[4:])) != len(b)-8 {
		t.Fatalf("bad header for %d bytes: % x", len(b), b[:wavHeader])
	}
	out := make([]int16, (len(b)-wavHeader)/2)
	for i := range out {
		out[i] = int16(binary.LittleEndian.Uint16(b[wavHeader+2*i:]))
	}
	return out
}

func near(a, b int16) bool { return max(a, b)-min(a, b) < 120 }

// Both sides end up in the file where they were said: each alone, both mixed
// (clipped, not wrapped), and silence where a packet was lost.
func TestRecorderMix(t *testing.T) {
	path := filepath.Join(t.TempDir(), "r.wav")
	r, err := NewRecorder(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := NewRecorder(path); err == nil {
		t.Fatal("wrote over a recording")
	}
	r.start = time.Now().Add(-500 * time.Millisecond)
	at := func(i int) time.Time { return r.start.Add(time.Duration(i) * 20 * time.Millisecond) }
	const them, us = 5000, 90000 // each side has its own clock
	r.add(fromThem, them, tone(4000), at(0))
	r.add(fromThem, them+160, tone(4000), at(1))
	// them+320 is lost
	r.add(fromUs, us, tone(-3000), at(1))
	r.add(fromUs, us+320, tone(30000), at(3)) // out of order with the next
	r.add(fromUs, us+160, tone(-3000), at(3))
	r.add(fromThem, them+480, tone(30000), at(3))
	length, err := r.Stop()
	if err != nil {
		t.Fatal(err)
	}
	if length < 500*time.Millisecond || length > 1500*time.Millisecond {
		t.Fatalf("length %v", length)
	}
	got := readWAV(t, path)
	for i, want := range []int16{4000, 1000, -3000, 32767, 0} {
		for _, k := range []int{0, frame - 1} {
			if v := got[i*frame+k]; !near(v, want) {
				t.Errorf("frame %d sample %d: %d, want about %d", i, k, v, want)
			}
		}
	}
	r.add(fromUs, us+480, tone(1), time.Now()) // after the end: ignored
}

// It writes as it goes, and one cut off by a restart can be finished.
func TestRecorderWritesAsItGoes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "r.wav")
	r, err := NewRecorder(path)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(1700 * time.Millisecond)
	st, err := os.Stat(path)
	if err != nil || st.Size() <= wavHeader {
		t.Fatalf("nothing on disk yet: %v %v", st.Size(), err)
	}
	cut := filepath.Join(t.TempDir(), "cut.wav")
	b, _ := os.ReadFile(path)
	_ = os.WriteFile(cut, b, 0o600)
	if _, err := FinishRecording(cut); err != nil {
		t.Fatal(err)
	}
	readWAV(t, cut)
	if _, err := r.Stop(); err != nil {
		t.Fatal(err)
	}
	readWAV(t, path)
}

func TestULawDecodes(t *testing.T) {
	for _, v := range []int16{0, 100, -100, 1000, -1000, 30000, -30000} {
		got := ulawToLinear[linearToULaw(v)]
		if d := int(got) - int(v); d > 1000 || d < -1000 || (v > 50) != (got > 50) {
			t.Errorf("%d came back as %d", v, got)
		}
	}
}
