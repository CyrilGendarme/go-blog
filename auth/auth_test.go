package auth

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func setup(t *testing.T) (*Verifier, ed25519.PrivateKey) {
	dir := t.TempDir()
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	pp, _, err := EncodeKeys(pub, priv)
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(dir, "writer.pem"), pp, 0o644)
	return &Verifier{KeysDir: dir}, priv
}

func TestSignature(t *testing.T) {
	v, priv := setup(t)
	body := []byte(`{"title":"x"}`)
	r := httptest.NewRequest("POST", "/api/blog/posts?x=1", strings.NewReader(string(body)))
	Sign(r, "writer", priv, body, time.Now())
	if id, err := v.Verify(r, body); err != nil || id != "writer" {
		t.Fatal(id, err)
	}
	if _, err := v.Verify(r, body); !errors.Is(err, ErrUnauthorized) {
		t.Fatal("replay accepted")
	}
	// tampered body, path, query
	for _, mut := range []func(){
		func() { body = []byte(`{"title":"y"}`) },
		func() { r.URL.Path = "/api/blog/images" },
		func() { r.URL.RawQuery = "x=2" },
	} {
		body = []byte(`{"title":"x"}`)
		r = httptest.NewRequest("POST", "/api/blog/posts?x=1", nil)
		Sign(r, "writer", priv, body, time.Now())
		mut()
		if _, err := v.Verify(r, body); err == nil {
			t.Fatal("tampered request accepted")
		}
	}
	// old timestamp, unknown key
	r = httptest.NewRequest("GET", "/api/blog/meta", nil)
	Sign(r, "writer", priv, nil, time.Now().Add(-10*time.Minute))
	if _, err := v.Verify(r, nil); err == nil {
		t.Fatal("old signature accepted")
	}
	r = httptest.NewRequest("GET", "/api/blog/meta", nil)
	Sign(r, "../../etc/x", priv, nil, time.Now())
	if _, err := v.Verify(r, nil); err == nil {
		t.Fatal("bad key id accepted")
	}
}

func TestToken(t *testing.T) {
	tok := "0123456789abcdef0123456789abcdef"
	v := &Verifier{TokenHashes: []string{HashToken(tok)}}
	r := httptest.NewRequest("GET", "/api/blog/meta", nil) // RemoteAddr 192.0.2.1
	r.Header.Set("Authorization", "Bearer "+tok)
	if _, err := v.Verify(r, nil); err == nil {
		t.Fatal("token over plain HTTP from the network accepted")
	}
	r.TLS = &tls.ConnectionState{}
	if _, err := v.Verify(r, nil); err != nil {
		t.Fatal(err)
	}
	r = httptest.NewRequest("GET", "/api/blog/meta", nil)
	r.RemoteAddr = "127.0.0.1:5555"
	r.Header.Set("Authorization", "Bearer "+tok)
	r.Header.Set("X-Forwarded-Proto", "https")
	if _, err := v.Verify(r, nil); err != nil {
		t.Fatal(err)
	}
	r.Header.Set("X-Forwarded-Proto", "http")
	if _, err := v.Verify(r, nil); err == nil {
		t.Fatal("proxied plain HTTP accepted")
	}
	r.Header.Set("Authorization", "Bearer wrong-token-wrong-token-wrong")
	r.Header.Set("X-Forwarded-Proto", "https")
	if _, err := v.Verify(r, nil); err == nil {
		t.Fatal("wrong token accepted")
	}
}

func TestRateLimit(t *testing.T) {
	v := &Verifier{TokenHashes: []string{HashToken("0123456789abcdef0123456789abcdef")}}
	for i := 0; i < maxFailures; i++ {
		r := httptest.NewRequest("GET", "/", nil)
		v.Verify(r, nil)
	}
	r := httptest.NewRequest("GET", "/", nil)
	r.TLS = &tls.ConnectionState{}
	r.Header.Set("Authorization", "Bearer 0123456789abcdef0123456789abcdef")
	if _, err := v.Verify(r, nil); err == nil || !strings.Contains(err.Error(), "too many") {
		t.Fatal(err)
	}
}
