// Command blog-client talks to a go-blog API.
//
//	blog-client keygen -id cyril                 # cyril.key (keep secret) + cyril.pem (copy to the server's keys dir)
//	blog-client token                            # a random bearer token and the SHA-256 for BLOG_API_TOKEN_SHA256
//
//	export BLOG_API_URL=https://www.example.com/api/blog BLOG_KEY_ID=cyril BLOG_KEY_FILE=~/cyril.key
//	blog-client meta
//	blog-client list [-lang fr] [-status published|draft|scheduled] [-category id]
//	blog-client get fr my-post
//	blog-client publish post.md [-lang fr] [-draft]   # Markdown file with YAML front matter; updates if it exists
//	blog-client upload photo.jpg                      # → /uploads/blog/<hash>.jpg
//	blog-client delete fr my-post
//	blog-client build
//
// BLOG_TOKEN can replace BLOG_KEY_ID/BLOG_KEY_FILE.
package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	blog "github.com/CyrilGendarme/go-blog"
	"github.com/CyrilGendarme/go-blog/auth"
	"github.com/CyrilGendarme/go-blog/client"
	"github.com/CyrilGendarme/go-blog/post"
)

func main() {
	if len(os.Args) < 2 {
		usage()
	}
	cmd, args := os.Args[1], os.Args[2:]
	ctx := context.Background()
	var err error
	switch cmd {
	case "keygen":
		err = keygen(args)
	case "token":
		err = token()
	case "meta":
		var m map[string]any
		if m, err = newClient().Meta(ctx); err == nil {
			print(m)
		}
	case "list":
		fs := flag.NewFlagSet("list", flag.ExitOnError)
		lang := fs.String("lang", "", "language")
		status := fs.String("status", "", "all, published, draft, scheduled")
		cat := fs.String("category", "", "category id")
		fs.Parse(args)
		q := url.Values{}
		for k, v := range map[string]string{"lang": *lang, "status": *status, "category": *cat} {
			if v != "" {
				q.Set(k, v)
			}
		}
		posts, total, e := newClient().List(ctx, q)
		if err = e; err == nil {
			for _, p := range posts {
				state := "published"
				if p.Draft {
					state = "draft"
				}
				date := ""
				if p.Date != nil {
					date = p.Date.Format("2006-01-02")
				}
				fmt.Printf("%-5s %-40s %-10s %-9s %s\n", p.Lang, p.Slug, date, state, p.Title)
			}
			fmt.Printf("%d post(s)\n", total)
		}
	case "get":
		if len(args) != 2 {
			usage()
		}
		var p *post.Post
		var tag string
		if p, tag, err = newClient().Get(ctx, args[0], args[1]); err == nil {
			fmt.Fprintln(os.Stderr, "ETag:", tag)
			print(p)
		}
	case "publish":
		err = publish(ctx, args)
	case "upload":
		if len(args) != 1 {
			usage()
		}
		var u string
		if u, err = newClient().UploadImage(ctx, args[0]); err == nil {
			fmt.Println(u)
		}
	case "delete":
		if len(args) != 2 {
			usage()
		}
		err = newClient().Delete(ctx, args[0], args[1])
	case "build":
		_, err = newClient().Do(ctx, "POST", "build", "", nil, nil, nil)
	default:
		usage()
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: blog-client keygen|token|meta|list|get|publish|upload|delete|build … (see go doc ./cmd/blog-client)")
	os.Exit(2)
}

func print(v any) {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	enc.Encode(v)
}

func newClient() *client.Client {
	base := os.Getenv("BLOG_API_URL")
	if base == "" {
		fmt.Fprintln(os.Stderr, "set BLOG_API_URL (e.g. https://www.example.com/api/blog)")
		os.Exit(2)
	}
	if t := os.Getenv("BLOG_TOKEN"); t != "" {
		return &client.Client{BaseURL: base, Token: t}
	}
	c, err := client.FromKeyFile(base, os.Getenv("BLOG_KEY_ID"), expand(os.Getenv("BLOG_KEY_FILE")))
	if err != nil {
		fmt.Fprintln(os.Stderr, "set BLOG_KEY_ID and BLOG_KEY_FILE (or BLOG_TOKEN):", err)
		os.Exit(2)
	}
	return c
}

func expand(p string) string {
	if strings.HasPrefix(p, "~/") {
		if h, err := os.UserHomeDir(); err == nil {
			return filepath.Join(h, p[2:])
		}
	}
	return p
}

func keygen(args []string) error {
	fs := flag.NewFlagSet("keygen", flag.ExitOnError)
	id := fs.String("id", "", "key id: lower-case letters, digits, - and _")
	dir := fs.String("out", ".", "output directory")
	fs.Parse(args)
	if *id == "" {
		return errors.New("-id is required")
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	pubPEM, privPEM, err := auth.EncodeKeys(pub, priv)
	if err != nil {
		return err
	}
	keyFile := filepath.Join(*dir, *id+".key")
	if _, err := os.Stat(keyFile); err == nil {
		return fmt.Errorf("%s exists", keyFile)
	}
	if err := os.WriteFile(keyFile, privPEM, 0o600); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(*dir, *id+".pem"), pubPEM, 0o644); err != nil {
		return err
	}
	fmt.Printf("private key: %s (keep it secret)\npublic key:  %s (copy it into the server's BLOG_API_KEYS_DIR)\n", keyFile, filepath.Join(*dir, *id+".pem"))
	return nil
}

func token() error {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return err
	}
	t := hex.EncodeToString(b)
	fmt.Printf("token (give to the client, BLOG_TOKEN): %s\nsha256 (server, BLOG_API_TOKEN_SHA256): %s\n", t, auth.HashToken(t))
	return nil
}

// publish sends a Markdown file: its YAML front matter (title, description,
// date, draft, image, imageAlt, author, blogCategories or categories, tags,
// translationKey, slug, lang) and its body. Local images in the front matter
// "image" are uploaded first. An existing post (same lang and slug) is updated.
func publish(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("publish", flag.ExitOnError)
	lang := fs.String("lang", "", "language (default: front matter lang, else the site's default)")
	draft := fs.Bool("draft", false, "publish as a draft")
	fs.Parse(args)
	if fs.NArg() != 1 {
		return errors.New("publish needs one Markdown file")
	}
	raw, err := os.ReadFile(fs.Arg(0))
	if err != nil {
		return err
	}
	doc := post.Parse(raw)
	p := doc.Post()
	fmLang, fmSlug := "", ""
	for _, e := range doc.Entries {
		v := strings.TrimSpace(e.Raw[strings.Index(e.Raw, ":")+1:])
		v = strings.Trim(v, `"'`)
		switch e.Key {
		case "lang":
			fmLang = v
		case "slug":
			fmSlug = v
		}
	}
	if *lang == "" {
		*lang = fmLang
	}
	if fmSlug == "" {
		fmSlug = strings.TrimSuffix(filepath.Base(fs.Arg(0)), filepath.Ext(fs.Arg(0)))
		if !post.ValidSlug(fmSlug) {
			fmSlug = ""
		}
	}
	c := newClient()
	if p.Image != "" && !strings.HasPrefix(p.Image, "/") && !strings.HasPrefix(p.Image, "https://") {
		img := p.Image
		if !filepath.IsAbs(img) {
			img = filepath.Join(filepath.Dir(fs.Arg(0)), img)
		}
		u, err := c.UploadImage(ctx, img)
		if err != nil {
			return fmt.Errorf("upload %s: %w", img, err)
		}
		p.Image = u
	}
	in := blog.Input{
		Title: &p.Title, Description: &p.Description, Body: &p.Body, Date: p.Date,
		Image: &p.Image, ImageAlt: &p.ImageAlt, Categories: &p.Categories, Tags: &p.Tags,
	}
	if p.Author != "" {
		in.Author = &p.Author
	}
	if p.TranslationKey != "" {
		in.TranslationKey = &p.TranslationKey
	}
	d := p.Draft || *draft
	in.Draft = &d
	if p.Featured {
		in.Featured = &p.Featured
	}
	if *lang != "" {
		in.Lang = lang
	}
	if fmSlug == "" {
		fmSlug = post.Slugify(p.Title)
	}
	in.Slug = &fmSlug
	if *lang != "" {
		if _, _, err := c.Get(ctx, *lang, fmSlug); err == nil {
			in.Lang, in.Slug = nil, nil
			out, err := c.Update(ctx, *lang, fmSlug, in, "")
			if err == nil {
				fmt.Printf("updated %s/%s\n", out.Lang, out.Slug)
			}
			return err
		}
	}
	out, err := c.Create(ctx, in)
	if err == nil {
		fmt.Printf("created %s/%s (%s)\n", out.Lang, out.Slug, out.Path)
	}
	return err
}
