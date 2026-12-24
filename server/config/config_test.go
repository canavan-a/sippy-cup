package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLines(t *testing.T) {
	for _, k := range os.Environ() {
		if strings.HasPrefix(k, "SIPPYCUP_") {
			t.Setenv(strings.SplitN(k, "=", 2)[0], "")
		}
	}
	pw := filepath.Join(t.TempDir(), "work")
	_ = os.WriteFile(pw, []byte("secret2\n"), 0o600)
	t.Setenv("SIPPYCUP_SIP_SERVER", "newyork3.voip.ms")
	t.Setenv("SIPPYCUP_SIP_USER", "592487_monkey")
	t.Setenv("SIPPYCUP_SIP_PASSWORD", "secret1")
	t.Setenv("SIPPYCUP_DID", "518-595-3475")
	t.Setenv("SIPPYCUP_SIP_LISTEN", "0.0.0.0:6000")
	t.Setenv("SIPPYCUP_LINE2_NAME", "Work")
	t.Setenv("SIPPYCUP_LINE2_SIP_USER", "592487_work")
	t.Setenv("SIPPYCUP_LINE2_SIP_PASSWORD_FILE", pw)
	t.Setenv("SIPPYCUP_LINE2_DID", "5185550142")

	lines, err := loadLines()
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) != 2 {
		t.Fatalf("%+v", lines)
	}
	a, b := lines[0], lines[1]
	if a.DID != "+15185953475" || a.User != "592487_monkey" || a.Password != "secret1" || a.Listen != "0.0.0.0:6000" {
		t.Fatalf("line 1: %+v", a)
	}
	if b.Name != "Work" || b.DID != "+15185550142" || b.Password != "secret2" || b.Server != "newyork3.voip.ms" || b.Port != 5060 || b.Listen != "0.0.0.0:6001" {
		t.Fatalf("line 2: %+v", b)
	}

	// Same number twice is a mistake.
	t.Setenv("SIPPYCUP_LINE2_DID", "5185953475")
	if _, err := loadLines(); err == nil {
		t.Fatal("duplicate DID accepted")
	}
	t.Setenv("SIPPYCUP_LINE2_DID", "5185550142")
	t.Setenv("SIPPYCUP_LINE2_SIP_PASSWORD_FILE", "")
	if _, err := loadLines(); err == nil || !strings.Contains(err.Error(), "LINE2_SIP_PASSWORD") {
		t.Fatalf("missing password: %v", err)
	}
}
