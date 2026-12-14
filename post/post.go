// Package post is the blog post model shared by the store, the API and the
// client: one post is one Hugo content file in one language.
package post

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode"
)

// ErrInvalid wraps every validation error (the API answers 400).
var ErrInvalid = errors.New("invalid post")

// Post is a blog post in one language. JSON is the API format; the content
// file holds the same values as front matter (see Document).
type Post struct {
	Lang        string     `json:"lang"`
	Slug        string     `json:"slug"`
	Title       string     `json:"title"`
	Description string     `json:"description,omitempty"`
	Body        string     `json:"body,omitempty"` // Markdown
	Date        *time.Time `json:"date,omitempty"` // publication date; a future date schedules the post
	Lastmod     *time.Time `json:"lastmod,omitempty"`
	Draft       bool       `json:"draft"`
	Featured    bool       `json:"featured,omitempty"`
	Image       string     `json:"image,omitempty"` // HTTPS URL or site path (/uploads/blog/…)
	ImageAlt    string     `json:"imageAlt,omitempty"`
	Author      string     `json:"author,omitempty"`     // author id from blog.yaml
	Categories  []string   `json:"categories,omitempty"` // category ids from blog.yaml
	Tags        []string   `json:"tags,omitempty"`
	// TranslationKey links the versions of a post in several languages.
	TranslationKey string `json:"translationKey,omitempty"`

	// Read only.
	Path string `json:"path,omitempty"` // content file, relative to the site root
}

// Rules are the site's requirements, from blog.yaml (api.*) and the config.
type Rules struct {
	Languages          []string
	Categories         []string // allowed ids; empty = any category is refused
	Authors            []string // allowed ids; empty = any author name
	RequireCategory    bool
	RequireImage       bool
	RequireDescription bool
	AllowShortcodes    bool
	MaxBodyBytes       int // default 200 KB
}

var (
	slugPattern = regexp.MustCompile(`^[\p{Ll}\p{Lo}\p{N}]+(?:-[\p{Ll}\p{Lo}\p{N}]+)*$`)
	idPattern   = regexp.MustCompile(`^[a-z0-9]+(?:[-_][a-z0-9]+)*$`)
	langPattern = regexp.MustCompile(`^[a-z]{2,3}(?:-[a-z0-9]{2,8})*$`)
)

// ValidSlug reports whether s is safe as a file name and URL segment:
// lower-case letters and digits separated by single dashes.
func ValidSlug(s string) bool { return len(s) <= 120 && slugPattern.MatchString(s) }

// ValidLang reports whether s looks like a Hugo language key (fr, en, pt-br).
func ValidLang(s string) bool { return langPattern.MatchString(s) }

// Slugify makes a slug from a title: "Été à Bruxelles !" → "ete-a-bruxelles".
func Slugify(title string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(title) {
		if f, ok := fold[r]; ok {
			if dash && b.Len() > 0 {
				b.WriteByte('-')
			}
			b.WriteString(f)
			dash = false
			continue
		}
		switch {
		case unicode.Is(unicode.Mn, r): // combining accents
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			if dash && b.Len() > 0 {
				b.WriteByte('-')
			}
			b.WriteRune(r)
			dash = false
		default:
			dash = b.Len() > 0
		}
	}
	s := b.String()
	for len(s) > 80 {
		i := strings.LastIndexByte(s[:80], '-')
		if i <= 0 {
			s = s[:80]
			break
		}
		s = s[:i]
	}
	return strings.Trim(s, "-")
}

// fold removes the accents of Latin letters (stdlib only, no x/text).
var fold = func() map[rune]string {
	m := map[rune]string{'ß': "ss", 'æ': "ae", 'œ': "oe", 'ø': "o", 'ł': "l", 'đ': "d", 'ð': "d", 'þ': "th"}
	for base, list := range map[string]string{
		"a": "àáâãäåāăą", "c": "çćĉċč", "e": "èéêëēĕėęě", "g": "ĝğġģ", "i": "ìíîïĩīĭįı",
		"n": "ñńņňŉ", "o": "òóôõöōŏő", "s": "śŝşšș", "t": "ţťŧț", "u": "ùúûüũūŭůűų",
		"y": "ýÿŷ", "z": "źżž", "h": "ĥħ", "j": "ĵ", "k": "ķ", "r": "ŕŗř", "w": "ŵ", "l": "ĺļľŀ",
	} {
		for _, r := range list {
			m[r] = base
		}
	}
	return m
}()

// ValidURL accepts an HTTPS URL or a site-relative path.
func ValidURL(v string) bool {
	if v == "" || len(v) > 2048 || strings.ContainsAny(v, "\\\"'<>\r\n\t ") {
		return false
	}
	if strings.HasPrefix(v, "/") {
		return !strings.HasPrefix(v, "//")
	}
	u, err := url.Parse(v)
	return err == nil && u.Scheme == "https" && u.Host != "" && u.User == nil
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func invalid(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, a...))
}

// Normalize trims and validates p in place. A missing slug is made from the title.
func (p *Post) Normalize(r Rules) error {
	p.Lang = strings.ToLower(strings.TrimSpace(p.Lang))
	p.Slug = strings.TrimSpace(p.Slug)
	p.Title = strings.TrimSpace(p.Title)
	p.Description = strings.TrimSpace(p.Description)
	p.Body = strings.TrimSpace(strings.ReplaceAll(p.Body, "\r\n", "\n"))
	p.Image = strings.TrimSpace(p.Image)
	p.ImageAlt = strings.TrimSpace(p.ImageAlt)
	p.Author = strings.TrimSpace(p.Author)
	p.TranslationKey = strings.TrimSpace(p.TranslationKey)
	p.Path = ""

	if !ValidLang(p.Lang) || (len(r.Languages) > 0 && !contains(r.Languages, p.Lang)) {
		return invalid("lang must be one of %s", strings.Join(r.Languages, ", "))
	}
	if p.Title == "" || len([]rune(p.Title)) > 200 || strings.ContainsAny(p.Title, "\r\n") {
		return invalid("title is required, one line, at most 200 characters")
	}
	if p.Slug == "" {
		p.Slug = Slugify(p.Title)
	}
	if !ValidSlug(p.Slug) {
		return invalid("slug must be lower-case letters and digits separated by dashes")
	}
	if len([]rune(p.Description)) > 500 {
		return invalid("description must be at most 500 characters")
	}
	if r.RequireDescription && p.Description == "" {
		return invalid("description is required")
	}
	max := r.MaxBodyBytes
	if max <= 0 {
		max = 200 << 10
	}
	if p.Body == "" || len(p.Body) > max {
		return invalid("body (Markdown) is required and must be at most %d bytes", max)
	}
	if !r.AllowShortcodes && (strings.Contains(p.Body, "{{<") || strings.Contains(p.Body, "{{%")) {
		return invalid("Hugo shortcodes are not allowed in the body")
	}
	if strings.Contains(p.Body, "\x00") {
		return invalid("body contains a NUL byte")
	}
	if p.Image != "" && !ValidURL(p.Image) {
		return invalid("image must be an HTTPS URL or a site path")
	}
	if r.RequireImage && p.Image == "" {
		return invalid("image is required")
	}
	if len([]rune(p.ImageAlt)) > 300 || strings.ContainsAny(p.ImageAlt, "\r\n") {
		return invalid("imageAlt must be one line, at most 300 characters")
	}
	if p.Author != "" {
		if len(r.Authors) > 0 && !contains(r.Authors, p.Author) {
			return invalid("author must be one of %s", strings.Join(r.Authors, ", "))
		}
		if len(p.Author) > 100 || strings.ContainsAny(p.Author, "\r\n") {
			return invalid("author is too long")
		}
	}
	if p.TranslationKey != "" && !idPattern.MatchString(p.TranslationKey) && !ValidSlug(p.TranslationKey) {
		return invalid("translationKey must look like a slug")
	}

	var cats []string
	for _, c := range p.Categories {
		c = strings.TrimSpace(c)
		if c == "" || contains(cats, c) {
			continue
		}
		if !contains(r.Categories, c) {
			return invalid("unknown category %q (declare it in blog.yaml)", c)
		}
		cats = append(cats, c)
	}
	if r.RequireCategory && len(cats) == 0 {
		return invalid("at least one category is required")
	}
	p.Categories = cats

	var tags []string
	for _, t := range p.Tags {
		t = strings.ToLower(strings.TrimSpace(t))
		if t == "" || contains(tags, t) {
			continue
		}
		if len([]rune(t)) > 40 || strings.ContainsAny(t, "/\\\"<>\r\n\t") {
			return invalid("tags must be at most 40 characters, without slashes, quotes or brackets")
		}
		tags = append(tags, t)
	}
	if len(tags) > 20 {
		return invalid("at most 20 tags")
	}
	p.Tags = tags

	if p.Date != nil {
		d := p.Date.UTC().Truncate(time.Second)
		if d.Year() < 1990 || d.Year() > 2200 {
			return invalid("date is out of range")
		}
		p.Date = &d
	}
	return nil
}

// Summary is p without its body (for lists).
func (p *Post) Summary() *Post {
	c := *p
	c.Body = ""
	return &c
}

// Published reports whether Hugo renders the post at time now.
func (p *Post) Published(now time.Time) bool {
	return !p.Draft && (p.Date == nil || !p.Date.After(now))
}
