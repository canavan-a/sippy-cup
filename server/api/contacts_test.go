package api

import (
	"net/http"
	"strings"
	"testing"
)

func TestContacts(t *testing.T) {
	_, srv, _ := setup(t)
	tok := login(t, srv)

	type list struct {
		Contacts []struct{ Number, Name string } `json:"contacts"`
	}
	var got list
	if code := call(t, srv, "GET", "/v1/contacts", tok, nil, &got); code != http.StatusOK || len(got.Contacts) != 0 {
		t.Fatalf("empty list: %d %+v", code, got)
	}

	// Any way of writing the number lands on the same contact.
	if code := call(t, srv, "PUT", "/v1/contacts/(212)%20555-0190", tok, map[string]string{"name": "  Mom  "}, nil); code != http.StatusOK {
		t.Fatalf("set: %d", code)
	}
	if code := call(t, srv, "PUT", "/v1/contacts/2125550190", tok, map[string]string{"name": "Mom   Cell"}, nil); code != http.StatusOK {
		t.Fatalf("rename: %d", code)
	}
	call(t, srv, "PUT", "/v1/contacts/+15185550111", tok, map[string]string{"name": "alice"}, nil)
	call(t, srv, "GET", "/v1/contacts", tok, nil, &got)
	if len(got.Contacts) != 2 || got.Contacts[0].Name != "alice" || got.Contacts[1].Number != "+12125550190" || got.Contacts[1].Name != "Mom Cell" {
		t.Fatalf("after set: %+v", got)
	}

	// Empty name forgets it.
	call(t, srv, "PUT", "/v1/contacts/+12125550190", tok, map[string]string{"name": ""}, nil)
	call(t, srv, "GET", "/v1/contacts", tok, nil, &got)
	if len(got.Contacts) != 1 || got.Contacts[0].Name != "alice" {
		t.Fatalf("after clear: %+v", got)
	}

	if code := call(t, srv, "PUT", "/v1/contacts/12", tok, map[string]string{"name": "x"}, nil); code != http.StatusBadRequest {
		t.Fatalf("bad number: %d", code)
	}
	if code := call(t, srv, "PUT", "/v1/contacts/+12125550190", tok, map[string]string{"name": strings.Repeat("a", 81)}, nil); code != http.StatusBadRequest {
		t.Fatalf("long name: %d", code)
	}
	if code := call(t, srv, "GET", "/v1/contacts", "", nil, nil); code != http.StatusUnauthorized {
		t.Fatalf("unauthed: %d", code)
	}
}
