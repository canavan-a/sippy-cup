package phone

import "testing"

func TestNormalize(t *testing.T) {
	for in, want := range map[string]string{
		"5185953475":            "+15185953475",
		"15185953475":           "+15185953475",
		"+1 (518) 595-3475":     "+15185953475",
		"518.595.3475":          "+15185953475",
		"sip:15185953475@x.com": "+15185953475",
	} {
		if got, ok := Normalize(in); !ok || got != want {
			t.Errorf("Normalize(%q) = %q, %v; want %q", in, got, ok, want)
		}
	}
	for _, in := range []string{"", "911", "5551234", "0185953475", "5180953475", "25185953475", "518595347x", "+44 20 7946 0958"} {
		if got, ok := Normalize(in); ok {
			t.Errorf("Normalize(%q) = %q; want rejected", in, got)
		}
	}
	if Dial("+15185953475") != "15185953475" {
		t.Error("Dial")
	}
}

func TestCallable(t *testing.T) {
	for in, want := range map[string]string{"911": "911", " 911 ": "911", "518-595-3475": "+15185953475"} {
		if got, ok := Callable(in); !ok || got != want {
			t.Errorf("Callable(%q) = %q, %v; want %q", in, got, ok, want)
		}
	}
	for _, in := range []string{"", "91", "9111", "1911", "+911", "411", "5551234"} {
		if got, ok := Callable(in); ok {
			t.Errorf("Callable(%q) = %q; want rejected", in, got)
		}
	}
	if Dial(Emergency) != "911" {
		t.Error("Dial(911)")
	}
}
