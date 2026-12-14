// Package blog is the posting API of the go-blog module: create, edit and
// delete blog posts of a multilingual Hugo site over HTTP, then rebuild it.
//
//	GET    /api/blog/meta                     languages, categories, authors (from blog.json)
//	GET    /api/blog/posts?lang=&category=&tag=&status=&limit=&offset=
//	POST   /api/blog/posts                    create (201, Location, ETag)
//	GET    /api/blog/posts/<lang>/<slug>      one post with its body (ETag)
//	PATCH  /api/blog/posts/<lang>/<slug>      change the fields given (PUT: same); If-Match optional
//	DELETE /api/blog/posts/<lang>/<slug>
//	POST   /api/blog/images                   multipart "file" → {"url": "/uploads/blog/<hash>.jpg"}
//	POST   /api/blog/build                    rebuild now
//
// Every request is authenticated (package auth). The posts stay plain Hugo
// content files: the files are the database, and they can still be edited by
// hand or kept in git. Each change is written, Hugo is run, and the change is
// undone if the build fails, so the live site never breaks. Posts dated in
// the future are published by a build at their date.
package blog

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/CyrilGendarme/go-blog/auth"
	"github.com/CyrilGendarme/go-blog/hugobuild"
	"github.com/CyrilGendarme/go-blog/post"
	"github.com/CyrilGendarme/go-blog/store"
)

// Config for New. SiteDir and one authentication method are required.
type Config struct {
	SiteDir   string // Hugo site source (holds hugo.toml and content/)
	PublicDir string // Hugo publishDir, default <SiteDir>/public
	Prefix    string // URL prefix, default "/api/blog"

	// From blog.json unless set here.
	Languages []string // first = default
	Section   string   // default "blog"

	Layout      store.Layout      // "" = detect (content/<lang>/ → dir, else suffix)
	ContentDirs map[string]string // dir layout: lang → content dir, default content/<lang>

	// Authentication (package auth): Ed25519 public keys and/or bearer token hashes.
	KeysDir     string
	TokenHashes []string

	// Build runs Hugo after each change; default hugobuild.Builder{Dir: SiteDir}.
	// NoBuild skips it (the site is built some other way, e.g. a CI job).
	Build   func(context.Context) error
	NoBuild bool

	UploadsDir      string // under static/, default blog.json api.uploadsDir or "uploads/blog"
	MaxImageBytes   int64  // default 10 MB
	MaxBodyBytes    int    // default 200 KB
	AllowShortcodes bool   // also api.allowShortcodes in blog.yaml

	// OnChange runs after a successful change ("create", "update", "delete").
	OnChange func(action string, p *post.Post)
	Logger   *log.Logger
	Now      func() time.Time
}

// Blog is the assembled API.
type Blog struct {
	Handler http.Handler
	Store   *store.Store
	Meta    *Meta

	cfg      Config
	verifier *auth.Verifier
	sched    *hugobuild.Scheduler
	log      *log.Logger
	mu       sync.Mutex // one change at a time
}

// Errors answered as 4xx.
var (
	ErrConflict      = errors.New("conflict")
	ErrPrecondition  = errors.New("the post changed since it was read (ETag)")
	ErrNotFound      = store.ErrNotFound
	ErrExists        = store.ErrExists
	ErrInvalid       = post.ErrInvalid
	ErrNoCredentials = errors.New("go-blog: set KeysDir (Ed25519 public keys) or TokenHashes")
)

// New loads blog.json and builds the handler.
func New(cfg Config) (*Blog, error) {
	if cfg.SiteDir == "" {
		cfg.SiteDir = "."
	}
	root, err := filepath.Abs(cfg.SiteDir)
	if err != nil {
		return nil, err
	}
	cfg.SiteDir = root
	if cfg.PublicDir == "" {
		cfg.PublicDir = filepath.Join(root, "public")
	}
	if cfg.Prefix == "" {
		cfg.Prefix = "/api/blog"
	}
	cfg.Prefix = "/" + strings.Trim(cfg.Prefix, "/")
	if cfg.Logger == nil {
		cfg.Logger = log.New(os.Stderr, "go-blog: ", log.LstdFlags)
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.MaxImageBytes == 0 {
		cfg.MaxImageBytes = 10 << 20
	}
	v := &auth.Verifier{KeysDir: cfg.KeysDir, TokenHashes: cfg.TokenHashes, Now: cfg.Now}
	if !v.Enabled() {
		return nil, ErrNoCredentials
	}
	if cfg.KeysDir != "" {
		if st, err := os.Stat(cfg.KeysDir); err != nil || !st.IsDir() {
			return nil, fmt.Errorf("go-blog: keys directory %q not found", cfg.KeysDir)
		}
	}
	if cfg.Build == nil && !cfg.NoBuild {
		b := &hugobuild.Builder{Dir: root}
		cfg.Build = b.Build
	}

	meta, err := LoadMeta(cfg.PublicDir)
	if err != nil {
		if len(cfg.Languages) == 0 {
			return nil, err
		}
		cfg.Logger.Printf("%v; using the configured languages", err)
		meta = &Meta{}
	}
	if len(cfg.Languages) == 0 {
		cfg.Languages = meta.langs()
	}
	if len(cfg.Languages) == 0 {
		return nil, errors.New("go-blog: no languages (blog.json or Config.Languages)")
	}
	if cfg.Section == "" {
		cfg.Section = meta.Section
	}
	if cfg.Section == "" {
		cfg.Section = "blog"
	}
	if strings.Contains(cfg.Section, "..") || strings.HasPrefix(cfg.Section, "/") {
		return nil, errors.New("go-blog: invalid section")
	}
	if cfg.UploadsDir == "" {
		cfg.UploadsDir = meta.API.UploadsDir
	}
	if cfg.UploadsDir == "" {
		cfg.UploadsDir = "uploads/blog"
	}
	cfg.UploadsDir = strings.Trim(filepath.ToSlash(cfg.UploadsDir), "/")
	if strings.Contains(cfg.UploadsDir, "..") {
		return nil, errors.New("go-blog: invalid uploads dir")
	}

	st := &store.Store{
		Root: root, Section: cfg.Section, Languages: cfg.Languages,
		Layout: cfg.Layout, ContentDirs: cfg.ContentDirs,
	}
	st.Detect()

	b := &Blog{Store: st, Meta: meta, cfg: cfg, verifier: v, log: cfg.Logger}
	b.sched = &hugobuild.Scheduler{
		Build:   func(ctx context.Context) error { return b.Rebuild(ctx) },
		OnError: func(err error) { b.log.Printf("scheduled build: %v", err) },
	}
	b.Handler = b.routes()
	return b, nil
}

// Start schedules the build for the next post dated in the future.
func (b *Blog) Start() { b.schedule() }

// Rules are the validation rules from blog.json and the config.
func (b *Blog) Rules() post.Rules {
	return post.Rules{
		Languages:          b.cfg.Languages,
		Categories:         b.Meta.categoryIDs(),
		Authors:            b.Meta.authorIDs(),
		RequireCategory:    b.Meta.API.RequireCategory,
		RequireImage:       b.Meta.API.RequireImage,
		RequireDescription: b.Meta.API.RequireDescription,
		AllowShortcodes:    b.cfg.AllowShortcodes || b.Meta.API.AllowShortcodes,
		MaxBodyBytes:       b.cfg.MaxBodyBytes,
	}
}

// Rebuild runs Hugo now and reschedules future posts.
func (b *Blog) Rebuild(ctx context.Context) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.build(ctx)
}

func (b *Blog) build(ctx context.Context) error {
	defer b.schedule()
	if b.cfg.Build == nil {
		return nil
	}
	return b.cfg.Build(ctx)
}

func (b *Blog) schedule() {
	if b.cfg.Build == nil {
		return
	}
	posts, err := b.Store.List("")
	if err != nil {
		b.log.Printf("schedule: %v", err)
		return
	}
	now := b.cfg.Now()
	var next time.Time
	for _, p := range posts {
		if !p.Draft && p.Date != nil && p.Date.After(now) && (next.IsZero() || p.Date.Before(next)) {
			next = *p.Date
		}
	}
	if !next.Equal(b.sched.Pending()) {
		b.sched.Next(next)
	}
}

// ETag of a content file.
func etag(path string) string {
	raw, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(raw)
	return `"` + hex.EncodeToString(sum[:12]) + `"`
}

// Input is a create or update request: nil fields are left unchanged on
// update (and take their default on create).
type Input struct {
	Lang           *string    `json:"lang"`
	Slug           *string    `json:"slug"`
	Title          *string    `json:"title"`
	Description    *string    `json:"description"`
	Body           *string    `json:"body"`
	Date           *time.Time `json:"date"`
	Draft          *bool      `json:"draft"`
	Featured       *bool      `json:"featured"`
	Image          *string    `json:"image"`
	ImageAlt       *string    `json:"imageAlt"`
	Author         *string    `json:"author"`
	Categories     *[]string  `json:"categories"`
	Tags           *[]string  `json:"tags"`
	TranslationKey *string    `json:"translationKey"`
	// TranslationOf links a new post to an existing one in another language.
	TranslationOf *Ref `json:"translationOf"`
}

// Ref names a post.
type Ref struct {
	Lang string `json:"lang"`
	Slug string `json:"slug"`
}

func (in *Input) apply(p *post.Post) {
	set := func(dst *string, src *string) {
		if src != nil {
			*dst = *src
		}
	}
	set(&p.Lang, in.Lang)
	set(&p.Slug, in.Slug)
	set(&p.Title, in.Title)
	set(&p.Description, in.Description)
	set(&p.Body, in.Body)
	set(&p.Image, in.Image)
	set(&p.ImageAlt, in.ImageAlt)
	set(&p.Author, in.Author)
	set(&p.TranslationKey, in.TranslationKey)
	if in.Date != nil {
		d := *in.Date
		p.Date = &d
	}
	if in.Draft != nil {
		p.Draft = *in.Draft
	}
	if in.Featured != nil {
		p.Featured = *in.Featured
	}
	if in.Categories != nil {
		p.Categories = append([]string(nil), (*in.Categories)...)
	}
	if in.Tags != nil {
		p.Tags = append([]string(nil), (*in.Tags)...)
	}
}

// change is the set of file writes of one operation, undone together.
type change struct {
	snaps []store.Snapshot
}

func (c *change) write(path string, data []byte) error {
	s, err := store.Take(path)
	if err != nil {
		return err
	}
	c.snaps = append(c.snaps, s)
	return store.WriteAtomic(path, data)
}

func (c *change) remove(path string) error {
	s, err := store.Take(path)
	if err != nil {
		return err
	}
	c.snaps = append(c.snaps, s)
	return os.Remove(path)
}

func (c *change) undo() error {
	var errs []error
	for i := len(c.snaps) - 1; i >= 0; i-- {
		errs = append(errs, c.snaps[i].Restore())
	}
	return errors.Join(errs...)
}

// commit builds the site, or undoes the change (and rebuilds) if the build fails.
func (b *Blog) commit(ctx context.Context, c *change) error {
	err := b.build(ctx)
	if err == nil {
		return nil
	}
	undoErr := c.undo()
	if undoErr == nil {
		if rebuildErr := b.build(ctx); rebuildErr != nil {
			undoErr = fmt.Errorf("rebuild after undo: %w", rebuildErr)
		}
	}
	return errors.Join(fmt.Errorf("%w (the change was undone)", err), undoErr)
}

// Create adds a post.
func (b *Blog) Create(ctx context.Context, in Input) (*post.Post, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	p := &post.Post{Author: b.Meta.DefaultAuthor, Draft: b.Meta.API.DefaultDraft}
	if in.Lang == nil && in.TranslationOf == nil && len(b.cfg.Languages) > 0 {
		l := b.cfg.Languages[0]
		in.Lang = &l
	}
	in.apply(p)
	if err := p.Normalize(b.Rules()); err != nil {
		return nil, err
	}
	if p.Date == nil {
		now := b.cfg.Now().UTC().Truncate(time.Second)
		p.Date = &now
	}
	if b.Store.Exists(p.Lang, p.Slug) {
		return nil, fmt.Errorf("%w: %s/%s", ErrExists, p.Lang, p.Slug)
	}
	c := &change{}
	if in.TranslationOf != nil {
		if err := b.linkTranslation(c, p, *in.TranslationOf); err != nil {
			c.undo()
			return nil, err
		}
	}
	if p.TranslationKey == "" {
		p.TranslationKey = p.Slug
	}
	if err := b.uniqueKey(p, ""); err != nil {
		c.undo()
		return nil, err
	}
	path, err := b.Store.NewPath(p.Lang, p.Slug)
	if err != nil {
		c.undo()
		return nil, err
	}
	doc := &post.Document{}
	if err := doc.Apply(p); err != nil {
		return nil, err
	}
	if err := c.write(path, doc.Render()); err != nil {
		c.undo()
		return nil, err
	}
	if err := b.commit(ctx, c); err != nil {
		return nil, err
	}
	out, _, err := b.Store.Get(p.Lang, p.Slug)
	if err == nil && b.cfg.OnChange != nil {
		b.cfg.OnChange("create", out)
	}
	return out, err
}

// linkTranslation gives p the translation key of the post ref (and writes
// the key into that post when it had none).
func (b *Blog) linkTranslation(c *change, p *post.Post, ref Ref) error {
	if ref.Lang == p.Lang {
		return fmt.Errorf("%w: translationOf must be in another language", ErrInvalid)
	}
	other, doc, err := b.Store.Get(ref.Lang, ref.Slug)
	if err != nil {
		return fmt.Errorf("translationOf: %w", err)
	}
	key := other.TranslationKey
	if key == "" {
		key = other.Slug
		other.TranslationKey = key
		if err := doc.Apply(other); err != nil {
			return fmt.Errorf("%w: translationOf: %v", ErrConflict, err)
		}
		if err := c.write(filepath.Join(b.Store.Root, filepath.FromSlash(other.Path)), doc.Render()); err != nil {
			return err
		}
	}
	if p.TranslationKey != "" && p.TranslationKey != key {
		return fmt.Errorf("%w: translationKey and translationOf disagree", ErrInvalid)
	}
	p.TranslationKey = key
	return nil
}

// uniqueKey: one post per language and translation key.
func (b *Blog) uniqueKey(p *post.Post, exceptSlug string) error {
	posts, err := b.Store.List(p.Lang)
	if err != nil {
		return err
	}
	for _, o := range posts {
		if o.Slug != exceptSlug && o.Slug != p.Slug && o.TranslationKey == p.TranslationKey && o.TranslationKey != "" {
			return fmt.Errorf("%w: %s/%s already has translationKey %q", ErrConflict, o.Lang, o.Slug, p.TranslationKey)
		}
	}
	return nil
}

// Get returns a post and its ETag.
func (b *Blog) Get(lang, slug string) (*post.Post, string, error) {
	p, _, err := b.Store.Get(lang, slug)
	if err != nil {
		return nil, "", err
	}
	return p, etag(filepath.Join(b.Store.Root, filepath.FromSlash(p.Path))), nil
}

// Update changes the fields given in. ifMatch ("" = skip) is the ETag the
// client read; a slug change renames the file.
func (b *Blog) Update(ctx context.Context, lang, slug string, in Input, ifMatch string) (*post.Post, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	old, doc, err := b.Store.Get(lang, slug)
	if err != nil {
		return nil, err
	}
	oldPath := filepath.Join(b.Store.Root, filepath.FromSlash(old.Path))
	if ifMatch != "" && ifMatch != "*" && ifMatch != etag(oldPath) {
		return nil, ErrPrecondition
	}
	if in.Lang != nil && *in.Lang != lang {
		return nil, fmt.Errorf("%w: a post cannot change language; create a translation instead", ErrInvalid)
	}
	if in.TranslationOf != nil {
		return nil, fmt.Errorf("%w: translationOf is for new posts; set translationKey", ErrInvalid)
	}
	p := *old
	in.apply(&p)
	if err := p.Normalize(b.Rules()); err != nil {
		return nil, err
	}
	if p.Date == nil {
		p.Date = old.Date
	}
	now := b.cfg.Now().UTC().Truncate(time.Second)
	p.Lastmod = &now
	if p.TranslationKey == "" {
		p.TranslationKey = old.TranslationKey
	}
	if err := b.uniqueKey(&p, slug); err != nil {
		return nil, err
	}
	if err := doc.Apply(&p); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrConflict, err)
	}
	c := &change{}
	newPath := oldPath
	if p.Slug != slug {
		if filepath.Base(oldPath) == "index.md" || strings.HasPrefix(filepath.Base(oldPath), "index.") {
			return nil, fmt.Errorf("%w: page bundles cannot be renamed through the API", ErrConflict)
		}
		if b.Store.Exists(lang, p.Slug) {
			return nil, fmt.Errorf("%w: %s/%s", ErrExists, lang, p.Slug)
		}
		if newPath, err = b.Store.NewPath(lang, p.Slug); err != nil {
			return nil, err
		}
	}
	if err := c.write(newPath, doc.Render()); err != nil {
		c.undo()
		return nil, err
	}
	if newPath != oldPath {
		if err := c.remove(oldPath); err != nil {
			c.undo()
			return nil, err
		}
	}
	if err := b.commit(ctx, c); err != nil {
		return nil, err
	}
	out, _, err := b.Store.Get(lang, p.Slug)
	if err == nil && b.cfg.OnChange != nil {
		b.cfg.OnChange("update", out)
	}
	return out, err
}

// Delete removes a post's file (the other languages stay).
func (b *Blog) Delete(ctx context.Context, lang, slug, ifMatch string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	p, _, err := b.Store.Get(lang, slug)
	if err != nil {
		return err
	}
	path := filepath.Join(b.Store.Root, filepath.FromSlash(p.Path))
	if ifMatch != "" && ifMatch != "*" && ifMatch != etag(path) {
		return ErrPrecondition
	}
	c := &change{}
	if err := c.remove(path); err != nil {
		return err
	}
	if err := b.commit(ctx, c); err != nil {
		return err
	}
	if b.cfg.OnChange != nil {
		b.cfg.OnChange("delete", p)
	}
	return nil
}
