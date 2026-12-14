// Package client calls the go-blog API with Ed25519-signed requests (or a
// bearer token). Use it from Go programs (an AI writer, a migration script),
// or through cmd/blog-client.
package client

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	blog "github.com/CyrilGendarme/go-blog"
	"github.com/CyrilGendarme/go-blog/auth"
	"github.com/CyrilGendarme/go-blog/post"
)

// Client of one site's API.
type Client struct {
	BaseURL string // e.g. https://www.example.com/api/blog
	KeyID   string
	Key     ed25519.PrivateKey
	Token   string // instead of KeyID/Key
	HTTP    *http.Client
}

// FromKeyFile loads a PEM private key written by "blog-client keygen".
func FromKeyFile(baseURL, keyID, keyFile string) (*Client, error) {
	raw, err := os.ReadFile(keyFile)
	if err != nil {
		return nil, err
	}
	k, err := auth.ParsePrivateKey(raw)
	if err != nil {
		return nil, err
	}
	return &Client{BaseURL: baseURL, KeyID: keyID, Key: k}, nil
}

// Error is a non-2xx answer.
type Error struct {
	Status  int
	Message string
}

func (e *Error) Error() string { return fmt.Sprintf("go-blog API: %d: %s", e.Status, e.Message) }

// Do sends a request and decodes the JSON answer into out (may be nil).
// It returns the response headers.
func (c *Client) Do(ctx context.Context, method, path string, contentType string, body []byte, out any, header http.Header) (http.Header, error) {
	u := strings.TrimRight(c.BaseURL, "/") + "/" + strings.TrimLeft(path, "/")
	req, err := http.NewRequestWithContext(ctx, method, u, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	for k, v := range header {
		req.Header[k] = v
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	req.Header.Set("Accept", "application/json")
	switch {
	case c.Key != nil:
		auth.Sign(req, c.KeyID, c.Key, body, time.Now())
	case c.Token != "":
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	hc := c.HTTP
	if hc == nil {
		hc = &http.Client{Timeout: 5 * time.Minute}
	}
	res, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(res.Body, 32<<20))
	if res.StatusCode >= 300 {
		var e struct{ Error string }
		if json.Unmarshal(data, &e) != nil || e.Error == "" {
			e.Error = strings.TrimSpace(string(data))
		}
		return res.Header, &Error{res.StatusCode, e.Error}
	}
	if out != nil && len(data) > 0 {
		if err := json.Unmarshal(data, out); err != nil {
			return res.Header, err
		}
	}
	return res.Header, nil
}

// Create a post. Fields left nil take the site's defaults.
func (c *Client) Create(ctx context.Context, in blog.Input) (*post.Post, error) {
	body, err := json.Marshal(in)
	if err != nil {
		return nil, err
	}
	var p post.Post
	_, err = c.Do(ctx, http.MethodPost, "posts", "application/json", body, &p, nil)
	return &p, err
}

// Get a post and its ETag.
func (c *Client) Get(ctx context.Context, lang, slug string) (*post.Post, string, error) {
	var p post.Post
	h, err := c.Do(ctx, http.MethodGet, "posts/"+url.PathEscape(lang)+"/"+url.PathEscape(slug), "", nil, &p, nil)
	if err != nil {
		return nil, "", err
	}
	return &p, h.Get("ETag"), nil
}

// Update changes the given fields. ifMatch ("" = none) protects against
// overwriting someone else's change.
func (c *Client) Update(ctx context.Context, lang, slug string, in blog.Input, ifMatch string) (*post.Post, error) {
	body, err := json.Marshal(in)
	if err != nil {
		return nil, err
	}
	var h http.Header
	if ifMatch != "" {
		h = http.Header{"If-Match": {ifMatch}}
	}
	var p post.Post
	_, err = c.Do(ctx, http.MethodPatch, "posts/"+url.PathEscape(lang)+"/"+url.PathEscape(slug), "application/json", body, &p, h)
	return &p, err
}

// Delete a post in one language.
func (c *Client) Delete(ctx context.Context, lang, slug string) error {
	_, err := c.Do(ctx, http.MethodDelete, "posts/"+url.PathEscape(lang)+"/"+url.PathEscape(slug), "", nil, nil, nil)
	return err
}

// List posts; query is e.g. url.Values{"lang": {"fr"}, "status": {"published"}}.
func (c *Client) List(ctx context.Context, query url.Values) ([]*post.Post, int, error) {
	var out struct {
		Total int          `json:"total"`
		Posts []*post.Post `json:"posts"`
	}
	p := "posts"
	if len(query) > 0 {
		p += "?" + query.Encode()
	}
	_, err := c.Do(ctx, http.MethodGet, p, "", nil, &out, nil)
	return out.Posts, out.Total, err
}

// UploadImage sends an image file and returns its site path for Post.Image
// or the Markdown body.
func (c *Client) UploadImage(ctx context.Context, file string) (string, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return "", err
	}
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, err := mw.CreateFormFile("file", filepath.Base(file))
	if err != nil {
		return "", err
	}
	fw.Write(data)
	mw.Close()
	var out struct{ URL string }
	_, err = c.Do(ctx, http.MethodPost, "images", mw.FormDataContentType(), buf.Bytes(), &out, nil)
	return out.URL, err
}

// Meta returns the site's languages, categories and authors.
func (c *Client) Meta(ctx context.Context) (map[string]any, error) {
	var out map[string]any
	_, err := c.Do(ctx, http.MethodGet, "meta", "", nil, &out, nil)
	return out, err
}

// Ptr is a helper for Input fields: client.Ptr("text").
func Ptr[T any](v T) *T { return &v }
