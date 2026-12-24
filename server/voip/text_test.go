package voip

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestSegments(t *testing.T) {
	if got := Segments("hi"); len(got) != 1 || got[0] != "hi" {
		t.Fatalf("short: %q", got)
	}
	if got := Segments(strings.Repeat("a", SegmentLimit)); len(got) != 1 {
		t.Fatalf("exactly one segment: %d parts", len(got))
	}

	words := strings.Repeat("hello world ", 40) // 480 chars
	parts := Segments(words)
	if len(parts) < 3 {
		t.Fatalf("want ≥3 parts, got %d", len(parts))
	}
	for i, p := range parts {
		if utf8.RuneCountInString(p) > SegmentLimit {
			t.Errorf("part %d is %d chars", i, utf8.RuneCountInString(p))
		}
		if strings.HasSuffix(p, " ") || strings.HasPrefix(p, " ") {
			t.Errorf("part %d has edge spaces: %q", i, p)
		}
		if i < len(parts)-1 && !strings.HasSuffix(p, "world") && !strings.HasSuffix(p, "hello") {
			t.Errorf("part %d split mid-word: %q", i, p[len(p)-10:])
		}
	}

	// No spaces: hard cut, and never through a multi-byte character.
	emoji := strings.Repeat("🙂", 200)
	for i, p := range Segments(emoji) {
		if !utf8.ValidString(p) || utf8.RuneCountInString(p) > SegmentLimit {
			t.Errorf("emoji part %d broken (%d runes)", i, utf8.RuneCountInString(p))
		}
	}
}
