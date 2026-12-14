// Package auth authenticates the blog API.
//
// Recommended: Ed25519 request signatures. The server holds only public keys,
// one file per client in a directory (<key-id>.pem, read on every request, so
// adding or removing a file grants or revokes access without a restart). The
// client signs
//
//	"go-blog-v1\n" + METHOD + "\n" + REQUEST-URI + "\n" + TIMESTAMP + "\n" + hex(sha256(body))
//
// and sends X-Blog-Key-Id, X-Blog-Timestamp (Unix seconds) and X-Blog-Signature
// (base64). A signature is valid 5 minutes and only once.
//
// Simpler, for tools that cannot sign (Node-RED, n8n, curl): bearer tokens.
// The server holds only their SHA-256, and accepts them over HTTPS only.
package auth

import (
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	HeaderKeyID     = "X-Blog-Key-Id"
	HeaderTimestamp = "X-Blog-Timestamp"
	HeaderSignature = "X-Blog-Signature"
	MaxClockSkew    = 5 * time.Minute
)

// ErrUnauthorized wraps every authentication failure.
var ErrUnauthorized = errors.New("unauthorized")

var keyIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

// Message is the byte string a client signs.
func Message(method, requestURI, timestamp string, body []byte) []byte {
	sum := sha256.Sum256(body)
	return []byte("go-blog-v1\n" + method + "\n" + requestURI + "\n" + timestamp + "\n" + hex.EncodeToString(sum[:]))
}

// Sign adds the signature headers to r (body must be the exact request body).
func Sign(r *http.Request, keyID string, key ed25519.PrivateKey, body []byte, now time.Time) {
	ts := strconv.FormatInt(now.Unix(), 10)
	sig := ed25519.Sign(key, Message(r.Method, r.URL.RequestURI(), ts, body))
	r.Header.Set(HeaderKeyID, keyID)
	r.Header.Set(HeaderTimestamp, ts)
	r.Header.Set(HeaderSignature, base64.StdEncoding.EncodeToString(sig))
}

// HashToken is what the server stores for a bearer token (hex SHA-256).
func HashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// Verifier checks requests.
type Verifier struct {
	KeysDir     string   // directory of <key-id>.pem Ed25519 public keys ("" = signatures off)
	TokenHashes []string // hex SHA-256 of accepted bearer tokens ("" entries ignored)
	// TrustProxy: requests from loopback may say X-Forwarded-Proto: https (a
	// reverse proxy on the same machine terminates TLS). Default true.
	TrustProxy *bool
	Now        func() time.Time

	mu       sync.Mutex
	seen     map[string]time.Time
	failures map[string][]time.Time
}

func (v *Verifier) now() time.Time {
	if v.Now != nil {
		return v.Now()
	}
	return time.Now()
}

// Enabled reports whether any method is configured.
func (v *Verifier) Enabled() bool {
	if v.KeysDir != "" {
		return true
	}
	for _, h := range v.TokenHashes {
		if h != "" {
			return true
		}
	}
	return false
}

// Verify authenticates r (body is the full request body) and returns the
// client name: the key id, or "token".
func (v *Verifier) Verify(r *http.Request, body []byte) (string, error) {
	ip := clientIP(r)
	if v.blocked(ip) {
		return "", fmt.Errorf("%w: too many failed attempts, wait a minute", ErrUnauthorized)
	}
	id, err := v.verify(r, body)
	if err != nil {
		v.fail(ip)
	}
	return id, err
}

func (v *Verifier) verify(r *http.Request, body []byte) (string, error) {
	if r.Header.Get(HeaderSignature) != "" {
		if v.KeysDir == "" {
			return "", fmt.Errorf("%w: signatures are not enabled", ErrUnauthorized)
		}
		return v.verifySignature(r, body)
	}
	if h := r.Header.Get("Authorization"); strings.HasPrefix(h, "Bearer ") {
		return v.verifyToken(r, strings.TrimSpace(h[7:]))
	}
	return "", fmt.Errorf("%w: missing credentials", ErrUnauthorized)
}

func (v *Verifier) verifySignature(r *http.Request, body []byte) (string, error) {
	keyID := r.Header.Get(HeaderKeyID)
	ts := r.Header.Get(HeaderTimestamp)
	sig, err := base64.StdEncoding.DecodeString(r.Header.Get(HeaderSignature))
	if !keyIDPattern.MatchString(keyID) || err != nil || len(sig) != ed25519.SignatureSize {
		return "", fmt.Errorf("%w: malformed signature headers", ErrUnauthorized)
	}
	sec, err := strconv.ParseInt(ts, 10, 64)
	if err != nil {
		return "", fmt.Errorf("%w: invalid timestamp", ErrUnauthorized)
	}
	now := v.now()
	at := time.Unix(sec, 0)
	if at.Before(now.Add(-MaxClockSkew)) || at.After(now.Add(MaxClockSkew)) {
		return "", fmt.Errorf("%w: timestamp outside the allowed window (check the clock)", ErrUnauthorized)
	}
	pub, err := v.publicKey(keyID)
	if err != nil {
		return "", err
	}
	if !ed25519.Verify(pub, Message(r.Method, r.URL.RequestURI(), ts, body), sig) {
		return "", fmt.Errorf("%w: signature does not match", ErrUnauthorized)
	}
	if !v.markSeen(string(sig), now) {
		return "", fmt.Errorf("%w: request replayed", ErrUnauthorized)
	}
	return keyID, nil
}

func (v *Verifier) publicKey(keyID string) (ed25519.PublicKey, error) {
	raw, err := os.ReadFile(filepath.Join(v.KeysDir, keyID+".pem"))
	if err != nil {
		return nil, fmt.Errorf("%w: unknown key %q", ErrUnauthorized, keyID)
	}
	return ParsePublicKey(raw)
}

// ParsePublicKey reads a PEM "PUBLIC KEY" (PKIX) Ed25519 key.
func ParsePublicKey(raw []byte) (ed25519.PublicKey, error) {
	block, _ := pem.Decode(raw)
	if block == nil || block.Type != "PUBLIC KEY" {
		return nil, errors.New("not a PEM public key")
	}
	k, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return nil, err
	}
	pub, ok := k.(ed25519.PublicKey)
	if !ok {
		return nil, errors.New("not an Ed25519 key")
	}
	return pub, nil
}

// ParsePrivateKey reads a PEM "PRIVATE KEY" (PKCS#8) Ed25519 key.
func ParsePrivateKey(raw []byte) (ed25519.PrivateKey, error) {
	block, _ := pem.Decode(raw)
	if block == nil || block.Type != "PRIVATE KEY" {
		return nil, errors.New("not a PEM private key")
	}
	k, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, err
	}
	priv, ok := k.(ed25519.PrivateKey)
	if !ok {
		return nil, errors.New("not an Ed25519 key")
	}
	return priv, nil
}

// EncodeKeys returns PEM files for a new key pair.
func EncodeKeys(pub ed25519.PublicKey, priv ed25519.PrivateKey) (pubPEM, privPEM []byte, err error) {
	pb, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		return nil, nil, err
	}
	sb, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		return nil, nil, err
	}
	return pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pb}),
		pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: sb}), nil
}

func (v *Verifier) verifyToken(r *http.Request, token string) (string, error) {
	if !v.secure(r) {
		return "", fmt.Errorf("%w: bearer tokens are accepted over HTTPS only", ErrUnauthorized)
	}
	if len(token) < 24 {
		return "", fmt.Errorf("%w: invalid token", ErrUnauthorized)
	}
	got := HashToken(token)
	ok := 0
	for _, h := range v.TokenHashes {
		h = strings.ToLower(strings.TrimSpace(h))
		if len(h) == len(got) {
			ok |= subtle.ConstantTimeCompare([]byte(h), []byte(got))
		}
	}
	if ok != 1 {
		return "", fmt.Errorf("%w: invalid token", ErrUnauthorized)
	}
	return "token", nil
}

// secure: TLS to this server, or TLS terminated by a local reverse proxy, or a
// direct call from this machine.
func (v *Verifier) secure(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	if !isLoopback(r.RemoteAddr) {
		return false
	}
	if v.TrustProxy == nil || *v.TrustProxy {
		if p := r.Header.Get("X-Forwarded-Proto"); p != "" {
			return strings.EqualFold(p, "https")
		}
	}
	return r.Header.Get("X-Forwarded-For") == ""
}

func (v *Verifier) markSeen(sig string, now time.Time) bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.seen == nil {
		v.seen = map[string]time.Time{}
	}
	for s, exp := range v.seen {
		if now.After(exp) {
			delete(v.seen, s)
		}
	}
	if _, dup := v.seen[sig]; dup {
		return false
	}
	v.seen[sig] = now.Add(2 * MaxClockSkew)
	return true
}

const (
	maxFailures   = 10
	failureWindow = time.Minute
)

func (v *Verifier) recent(ip string, now time.Time) []time.Time {
	var keep []time.Time
	for _, t := range v.failures[ip] {
		if now.Sub(t) < failureWindow {
			keep = append(keep, t)
		}
	}
	return keep
}

func (v *Verifier) blocked(ip string) bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.failures == nil {
		return false
	}
	k := v.recent(ip, v.now())
	v.failures[ip] = k
	if len(k) == 0 {
		delete(v.failures, ip)
	}
	return len(k) >= maxFailures
}

func (v *Verifier) fail(ip string) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.failures == nil {
		v.failures = map[string][]time.Time{}
	}
	if len(v.failures) > 10000 { // bounded memory
		v.failures = map[string][]time.Time{}
	}
	now := v.now()
	v.failures[ip] = append(v.recent(ip, now), now)
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	if isLoopback(r.RemoteAddr) {
		if f := r.Header.Get("X-Forwarded-For"); f != "" {
			parts := strings.Split(f, ",")
			return strings.TrimSpace(parts[len(parts)-1])
		}
	}
	return host
}

func isLoopback(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		host = addr
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
