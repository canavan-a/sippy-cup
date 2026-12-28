package media

import (
	"testing"
	"time"

	"github.com/pion/rtp"
)

func TestRestamper(t *testing.T) {
	r := restamper{seq: 65530, ts: 1<<32 - 500} // wraps both on the way
	now := time.Now()
	type out struct {
		seq uint16
		ts  uint32
	}
	send := func(ssrc uint32, n uint16) (out, bool) {
		t.Helper()
		now = now.Add(20 * time.Millisecond)
		s, ts, ok := r.next(&rtp.Header{SSRC: ssrc, SequenceNumber: n, Timestamp: uint32(n) * frame}, now)
		return out{s, ts}, ok
	}
	first, _ := send(1, 100)
	at := func(k int) out { return out{first.seq + uint16(k), first.ts + uint32(k*frame)} }
	want := func(name string, got out, ok bool, k int) {
		t.Helper()
		if !ok || got != at(k) {
			t.Fatalf("%s: got %v %v, want %v", name, got, ok, at(k))
		}
	}
	// Swapped packets keep their own places, and the clock doesn't run ahead.
	for i := 1; i < 1000; i += 2 {
		got, ok := send(1, uint16(100+i+1))
		want("early", got, ok, i+1)
		got, ok = send(1, uint16(100+i))
		want("late", got, ok, i)
	}
	if r.late != 500 || r.lost != 0 {
		t.Fatalf("late %d lost %d", r.late, r.lost)
	}
	// A lost packet leaves its gap; a repeat is dropped.
	got, ok := send(1, 1102)
	want("after a loss", got, ok, 1002)
	if _, ok = send(1, 1102); ok || r.lost != 1 {
		t.Fatalf("repeat sent %v, lost %d", ok, r.lost)
	}
	// Our own packet goes next; nothing may go out from before it.
	if s := r.splice(); s != at(1003).seq {
		t.Fatalf("splice %d", s)
	}
	if _, ok = send(1, 1101); ok {
		t.Fatal("a late packet went out under a used number")
	}
	got, ok = send(1, 1103)
	if !ok || got != (out{at(1004).seq, at(1003).ts}) {
		t.Fatalf("after a splice: %v %v", got, ok)
	}
	// Another source, on an unrelated clock, follows on by the time passed.
	before := got
	now = now.Add(80 * time.Millisecond)
	got, ok = send(2, 40000)
	if !ok || got != (out{before.seq + 1, before.ts + 5*frame}) {
		t.Fatalf("new source: %v after %v", got, before)
	}
}
