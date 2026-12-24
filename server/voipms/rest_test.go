package voipms

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestSendMMS(t *testing.T) {
	var got map[string]string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseMultipartForm(1 << 20)
		got = map[string]string{}
		for k, v := range r.MultipartForm.Value {
			got[k] = v[0]
		}
		if got["api_password"] != "pw" {
			_, _ = w.Write([]byte(`{"status":"invalid_credentials"}`))
			return
		}
		_, _ = w.Write([]byte(`{"status":"success","mms":23434}`))
	}))
	defer srv.Close()
	c := New("me@example.com", "pw")
	c.Endpoint = srv.URL
	id, err := c.SendMMS(context.Background(), "+15185953475", "+15185550001", "hi", [][]byte{[]byte("img")})
	if err != nil || id != "23434" {
		t.Fatalf("%q %v", id, err)
	}
	if got["method"] != "sendMMS" || got["did"] != "5185953475" || got["dst"] != "5185550001" ||
		got["message"] != "hi" || got["media1"] != base64.StdEncoding.EncodeToString([]byte("img")) {
		t.Fatalf("sent %v", got)
	}
	c.Password = "bad"
	if _, err := c.SendMMS(context.Background(), "+15185953475", "+15185550001", "hi", nil); err == nil {
		t.Fatal("no error for bad credentials")
	}
}
