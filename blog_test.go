package blog_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	blog "github.com/CyrilGendarme/go-blog"
	"github.com/CyrilGendarme/go-blog/auth"
	"github.com/CyrilGendarme/go-blog/client"
)

const meta = `{"version":1,"section":"blog","defaultLang":"fr",
 "languages":[{"lang":"fr","prefix":"/fr"},{"lang":"en","prefix":"/en"}],
 "categories":[{"id":"news"},{"id":"tips"}],"authors":[{"id":"cyril","name":"Cyril"}],
 "defaultAuthor":"cyril","api":{"requireCategory":true,"uploadsDir":"uploads/blog"}}`

type env struct {
	root   string
	b      *blog.Blog
	c      *client.Client
	builds int
	fail   bool
}

func setup(t *testing.T) *env {
	t.Helper()
	e := &env{root: t.TempDir()}
	keys := filepath.Join(e.root, "keys")
	os.MkdirAll(keys, 0o755)
	os.MkdirAll(filepath.Join(e.root, "public"), 0o755)
	os.MkdirAll(filepath.Join(e.root, "content", "fr", "blog"), 0o755)
	os.MkdirAll(filepath.Join(e.root, "content", "en", "blog"), 0o755)
	os.WriteFile(filepath.Join(e.root, "public", "blog.json"), []byte(meta), 0o644)
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	pp, _, _ := auth.EncodeKeys(pub, priv)
	os.WriteFile(filepath.Join(keys, "writer.pem"), pp, 0o644)
	b, err := blog.New(blog.Config{
		SiteDir: e.root, KeysDir: keys,
		Build: func(context.Context) error {
			e.builds++
			if e.fail {
				return errors.New("hugo build failed: boom")
			}
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	e.b = b
	srv := httptest.NewServer(b.Handler)
	t.Cleanup(srv.Close)
	e.c = &client.Client{BaseURL: srv.URL + "/api/blog", KeyID: "writer", Key: priv}
	return e
}

func s(v string) *string { return &v }

func TestCreateGetUpdateDelete(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	p, err := e.c.Create(ctx, blog.Input{Title: s("Été à Bruxelles"), Body: s("Bonjour **le monde**"), Categories: &[]string{"news"}, Tags: &[]string{"Été"}})
	if err != nil {
		t.Fatal(err)
	}
	if p.Lang != "fr" || p.Slug != "ete-a-bruxelles" || p.Author != "cyril" || p.TranslationKey != "ete-a-bruxelles" || p.Date == nil || p.Path != "content/fr/blog/ete-a-bruxelles.md" {
		t.Fatalf("%+v", p)
	}
	if e.builds != 1 {
		t.Fatal(e.builds)
	}
	// duplicate
	if _, err := e.c.Create(ctx, blog.Input{Title: s("Été à Bruxelles"), Body: s("x"), Categories: &[]string{"news"}}); status(err) != 409 {
		t.Fatal(err)
	}
	// validation
	if _, err := e.c.Create(ctx, blog.Input{Title: s("No category"), Body: s("x")}); status(err) != 400 {
		t.Fatal(err)
	}
	// translation
	en, err := e.c.Create(ctx, blog.Input{Lang: s("en"), Title: s("Summer in Brussels"), Body: s("Hello"), Categories: &[]string{"news"},
		TranslationOf: &blog.Ref{Lang: "fr", Slug: "ete-a-bruxelles"}})
	if err != nil || en.TranslationKey != "ete-a-bruxelles" || en.Path != "content/en/blog/summer-in-brussels.md" {
		t.Fatal(err, en)
	}
	// get + If-Match update + rename
	got, tag, err := e.c.Get(ctx, "fr", "ete-a-bruxelles")
	if err != nil || got.Body != "Bonjour **le monde**" || tag == "" {
		t.Fatal(err, got, tag)
	}
	up, err := e.c.Update(ctx, "fr", "ete-a-bruxelles", blog.Input{Slug: s("ete-bruxelles"), Draft: ptr(true)}, tag)
	if err != nil || up.Slug != "ete-bruxelles" || !up.Draft || up.Lastmod == nil || up.Title != "Été à Bruxelles" {
		t.Fatal(err, up)
	}
	if _, err := os.Stat(filepath.Join(e.root, "content/fr/blog/ete-a-bruxelles.md")); !os.IsNotExist(err) {
		t.Fatal("old file kept")
	}
	if _, err := e.c.Update(ctx, "fr", "ete-bruxelles", blog.Input{Title: s("x")}, tag); status(err) != 412 {
		t.Fatal("stale ETag accepted", err)
	}
	// list
	posts, total, err := e.c.List(ctx, url.Values{"status": {"draft"}})
	if err != nil || total != 1 || posts[0].Slug != "ete-bruxelles" || posts[0].Body != "" {
		t.Fatal(err, total, posts)
	}
	// delete
	if err := e.c.Delete(ctx, "fr", "ete-bruxelles"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.c.Get(ctx, "fr", "ete-bruxelles"); status(err) != 404 {
		t.Fatal(err)
	}
}

func TestBuildFailureIsUndone(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	if _, err := e.c.Create(ctx, blog.Input{Title: s("Keep me"), Body: s("v1"), Categories: &[]string{"news"}}); err != nil {
		t.Fatal(err)
	}
	e.fail = true
	if _, err := e.c.Update(ctx, "fr", "keep-me", blog.Input{Body: s("v2")}, ""); status(err) != 500 || !strings.Contains(err.Error(), "boom") {
		t.Fatal(err)
	}
	if _, err := e.c.Create(ctx, blog.Input{Title: s("Never"), Body: s("x"), Categories: &[]string{"news"}}); err == nil {
		t.Fatal("should fail")
	}
	e.fail = false
	p, _, _ := e.c.Get(ctx, "fr", "keep-me")
	if p.Body != "v1" {
		t.Fatal(p.Body)
	}
	if _, _, err := e.c.Get(ctx, "fr", "never"); status(err) != 404 {
		t.Fatal(err)
	}
}

func TestAuthRequired(t *testing.T) {
	e := setup(t)
	res, err := http.Get(strings.TrimSuffix(e.c.BaseURL, "/api/blog") + "/api/blog/meta")
	if err != nil || res.StatusCode != 401 {
		t.Fatal(err, res.StatusCode)
	}
	if _, err := e.c.Meta(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestImages(t *testing.T) {
	e := setup(t)
	img := image.NewRGBA(image.Rect(0, 0, 4, 3))
	img.Set(1, 1, color.Black)
	var buf bytes.Buffer
	png.Encode(&buf, img)
	f := filepath.Join(t.TempDir(), "x.png")
	os.WriteFile(f, buf.Bytes(), 0o644)
	u, err := e.c.UploadImage(context.Background(), f)
	if err != nil || !strings.HasPrefix(u, "/uploads/blog/") || !strings.HasSuffix(u, ".png") {
		t.Fatal(err, u)
	}
	for _, p := range []string{"static" + u, "public" + u} {
		if _, err := os.Stat(filepath.Join(e.root, p)); err != nil {
			t.Fatal(err)
		}
	}
	os.WriteFile(f, []byte("<svg onload=alert(1)>"), 0o644)
	if _, err := e.c.UploadImage(context.Background(), f); status(err) != 400 {
		t.Fatal(err)
	}
}

func TestScheduledBuild(t *testing.T) {
	e := setup(t)
	future := time.Now().Add(time.Hour)
	if _, err := e.c.Create(context.Background(), blog.Input{Title: s("Later"), Body: s("x"), Date: &future, Categories: &[]string{"tips"}}); err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	m, _ = e.c.Meta(context.Background())
	if m["scheduledBuild"] == nil {
		t.Fatal("no build scheduled", m)
	}
	posts, _, _ := e.c.List(context.Background(), url.Values{"status": {"scheduled"}})
	if len(posts) != 1 {
		t.Fatal(posts)
	}
}

func ptr[T any](v T) *T { return &v }

func status(err error) int {
	var e *client.Error
	if errors.As(err, &e) {
		return e.Status
	}
	return 0
}
