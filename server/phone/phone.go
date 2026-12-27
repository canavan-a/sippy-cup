// Package phone normalizes North American numbers. Everything is stored and
// shown as E.164 (+15185551234); VoIP.ms is sent 11 digits (15185551234).
package phone

import "strings"

// Normalize turns "518-555-1234", "(518) 555 1234", "15185551234",
// "+1 518 555 1234" or "sip:15185551234@host" into "+15185551234". ok is
// false for anything that isn't a 10-digit NANP number.
func Normalize(s string) (string, bool) {
	s = strings.TrimPrefix(strings.TrimPrefix(s, "sips:"), "sip:")
	if at := strings.IndexByte(s, '@'); at >= 0 {
		s = s[:at]
	}
	var d []byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= '0' && c <= '9':
			d = append(d, c)
		case c == '+' || c == '-' || c == ' ' || c == '(' || c == ')' || c == '.':
		default:
			return "", false
		}
	}
	if len(d) == 11 && d[0] == '1' {
		d = d[1:]
	}
	// NANP: area code and exchange can't start with 0 or 1.
	if len(d) != 10 || d[0] < '2' || d[3] < '2' {
		return "", false
	}
	return "+1" + string(d), true
}

// Emergency is the one short number that can be called (never texted).
const Emergency = "911"

// Callable is Normalize for a number to call: it takes 911 too.
func Callable(s string) (string, bool) {
	if strings.TrimSpace(s) == Emergency {
		return Emergency, true
	}
	return Normalize(s)
}

// Dial is how VoIP.ms wants a normalized number: 1 + 10 digits, which works
// in both its North American and international dialing modes. 911 stays 911.
func Dial(e164 string) string { return strings.TrimPrefix(e164, "+") }
