package post

import (
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"
)

// ErrFormat: the file's front matter is TOML or JSON. Such posts can be read,
// but only posts with YAML front matter (or none) are rewritten by the API.
var ErrFormat = errors.New("only posts with YAML front matter can be edited through the API")

// Document is a content file: front matter entries and the Markdown body.
// Entries the API does not manage (slug, aliases, url, cascade, custom
// params…) are kept as they are, with their comments, when a post is saved.
type Document struct {
	Format  string // "yaml", "toml", "json" or "" (no front matter)
	Entries []Entry
	Body    string
}

// Entry is one top-level front matter key with its raw text: the key line,
// the indented lines that follow it, and the comment lines just above it.
type Entry struct {
	Key string // "" for leading/trailing comments
	Raw string
}

// The front matter keys the API writes, in this order.
var managed = []string{"title", "description", "date", "lastmod", "draft", "featured",
	"image", "imageAlt", "author", "blogCategories", "tags", "translationKey"}

// Parse reads a Hugo content file.
func Parse(raw []byte) *Document {
	text := strings.ReplaceAll(string(raw), "\r\n", "\n")
	text = strings.TrimPrefix(text, "\ufeff")
	d := &Document{}
	var fm string
	switch {
	case strings.HasPrefix(text, "---\n"):
		end := strings.Index(text[3:], "\n---")
		if end < 0 {
			d.Body = text
			return d
		}
		fm = text[4 : 3+end+1]
		rest := text[3+end+4:]
		if i := strings.IndexByte(rest, '\n'); i >= 0 {
			rest = rest[i+1:]
		} else {
			rest = ""
		}
		d.Format, d.Body = "yaml", rest
	case strings.HasPrefix(text, "+++\n"):
		end := strings.Index(text[3:], "\n+++")
		if end < 0 {
			d.Body = text
			return d
		}
		fm = text[4 : 3+end+1]
		rest := text[3+end+4:]
		if i := strings.IndexByte(rest, '\n'); i >= 0 {
			rest = rest[i+1:]
		} else {
			rest = ""
		}
		d.Format, d.Body = "toml", rest
	case strings.HasPrefix(text, "{"):
		d.Format = "json"
		dec := json.NewDecoder(strings.NewReader(text))
		var m map[string]json.RawMessage
		if err := dec.Decode(&m); err != nil {
			d.Format, d.Body = "", text
			return d
		}
		for k, v := range m {
			d.Entries = append(d.Entries, Entry{Key: k, Raw: k + ": " + string(v) + "\n"})
		}
		d.Body = text[dec.InputOffset():]
		d.Body = strings.TrimLeft(d.Body, "\n")
		return d
	default:
		d.Body = text
		return d
	}
	var cur *Entry
	var pending strings.Builder
	sep := ":"
	if d.Format == "toml" {
		sep = "="
	}
	for _, line := range strings.SplitAfter(fm, "\n") {
		if line == "" {
			continue
		}
		trim := strings.TrimSpace(line)
		top := line[0] != ' ' && line[0] != '\t' && line[0] != '-' && line[0] != '#' && line[0] != '['
		key := ""
		if top {
			if i := strings.Index(line, sep); i > 0 {
				key = strings.Trim(strings.TrimSpace(line[:i]), `"'`)
			}
		}
		switch {
		case key != "":
			d.Entries = append(d.Entries, Entry{Key: key, Raw: pending.String() + line})
			pending.Reset()
			cur = &d.Entries[len(d.Entries)-1]
		case strings.HasPrefix(trim, "#") || trim == "":
			pending.WriteString(line)
		case cur != nil:
			cur.Raw += pending.String() + line
			pending.Reset()
		default:
			pending.WriteString(line)
		}
	}
	if pending.Len() > 0 {
		d.Entries = append(d.Entries, Entry{Raw: pending.String()})
	}
	return d
}

func (d *Document) get(key string) (string, bool) {
	for _, e := range d.Entries {
		if e.Key == key {
			v := e.Raw
			// drop leading comments and the key itself
			for strings.HasPrefix(strings.TrimSpace(v), "#") || strings.HasPrefix(v, "\n") {
				i := strings.IndexByte(v, '\n')
				if i < 0 {
					return "", true
				}
				v = v[i+1:]
			}
			sep := ":"
			if d.Format == "toml" {
				sep = "="
			}
			if i := strings.Index(v, sep); i >= 0 {
				v = v[i+1:]
			}
			return strings.TrimSpace(v), true
		}
	}
	return "", false
}

// Post reads the managed values. lang, slug and path come from the store.
func (d *Document) Post() *Post {
	p := &Post{Body: strings.TrimSpace(d.Body)}
	str := func(k string) string { v, _ := d.get(k); return scalar(v) }
	p.Title = str("title")
	p.Description = str("description")
	if p.Description == "" {
		p.Description = firstNonEmpty(str("summary"), str("excerpt"))
	}
	p.Date = parseTime(firstNonEmpty(str("date"), str("publishDate")))
	p.Lastmod = parseTime(str("lastmod"))
	p.Draft = str("draft") == "true"
	p.Featured = str("featured") == "true"
	p.Image = str("image")
	p.ImageAlt = str("imageAlt")
	p.Author = str("author")
	if v, ok := d.get("blogCategories"); ok {
		p.Categories = list(v)
	} else if v, ok := d.get("categories"); ok {
		p.Categories = list(v)
	}
	if v, ok := d.get("tags"); ok {
		p.Tags = list(v)
	}
	p.TranslationKey = str("translationKey")
	return p
}

// Apply writes p's values into the front matter, replacing the managed keys
// in place and keeping every other entry.
func (d *Document) Apply(p *Post) error {
	if d.Format != "yaml" && d.Format != "" {
		return ErrFormat
	}
	d.Format = "yaml"
	values := map[string]any{
		"title": p.Title, "description": p.Description, "image": p.Image, "imageAlt": p.ImageAlt,
		"author": p.Author, "translationKey": p.TranslationKey,
	}
	if p.Date != nil {
		values["date"] = p.Date.UTC().Format(time.RFC3339)
	}
	if p.Lastmod != nil {
		values["lastmod"] = p.Lastmod.UTC().Format(time.RFC3339)
	}
	if p.Draft {
		values["draft"] = true
	}
	if p.Featured {
		values["featured"] = true
	}
	if len(p.Categories) > 0 {
		values["blogCategories"] = p.Categories
	}
	if len(p.Tags) > 0 {
		values["tags"] = p.Tags
	}
	line := func(k string) string {
		v, ok := values[k]
		if !ok || v == "" {
			return ""
		}
		b, _ := json.Marshal(v) // JSON values are valid YAML: no injection, no YAML library
		return k + ": " + string(b) + "\n"
	}
	done := map[string]bool{}
	var out []Entry
	for _, e := range d.Entries {
		// a post that used "categories" or "summary" moves to the managed keys
		if (e.Key == "categories" && len(p.Categories) > 0) || e.Key == "summary" && p.Description != "" {
			continue
		}
		if !isManaged(e.Key) {
			out = append(out, e)
			continue
		}
		done[e.Key] = true
		if l := line(e.Key); l != "" {
			out = append(out, Entry{Key: e.Key, Raw: leadingComments(e.Raw) + l})
		}
	}
	for _, k := range managed {
		if !done[k] {
			if l := line(k); l != "" {
				out = append(out, Entry{Key: k, Raw: l})
			}
		}
	}
	// keep the managed keys first, in their usual order, for readable files
	ordered := make([]Entry, 0, len(out))
	for _, k := range managed {
		for _, e := range out {
			if e.Key == k {
				ordered = append(ordered, e)
			}
		}
	}
	for _, e := range out {
		if !isManaged(e.Key) {
			ordered = append(ordered, e)
		}
	}
	d.Entries = ordered
	d.Body = p.Body
	return nil
}

// Render writes the file back.
func (d *Document) Render() []byte {
	var b strings.Builder
	if d.Format == "yaml" {
		b.WriteString("---\n")
		for _, e := range d.Entries {
			b.WriteString(e.Raw)
			if !strings.HasSuffix(e.Raw, "\n") {
				b.WriteByte('\n')
			}
		}
		b.WriteString("---\n")
	}
	if body := strings.TrimSpace(d.Body); body != "" {
		b.WriteString("\n")
		b.WriteString(body)
		b.WriteString("\n")
	}
	return []byte(b.String())
}

func isManaged(k string) bool {
	for _, m := range managed {
		if m == k {
			return true
		}
	}
	return false
}

func leadingComments(raw string) string {
	var b strings.Builder
	for _, l := range strings.SplitAfter(raw, "\n") {
		t := strings.TrimSpace(l)
		if t != "" && !strings.HasPrefix(t, "#") {
			break
		}
		b.WriteString(l)
	}
	return b.String()
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}

// scalar decodes a YAML/TOML/JSON scalar: "json", 'single', or bare (with an
// optional trailing # comment).
func scalar(v string) string {
	v = strings.TrimSpace(v)
	switch {
	case strings.HasPrefix(v, `"`):
		var s string
		if end := closingQuote(v); end > 0 {
			if json.Unmarshal([]byte(v[:end+1]), &s) == nil {
				return s
			}
			if u, err := strconv.Unquote(v[:end+1]); err == nil {
				return u
			}
		}
		return strings.Trim(v, `"`)
	case strings.HasPrefix(v, "'"):
		if end := strings.LastIndex(v, "'"); end > 0 {
			return strings.ReplaceAll(v[1:end], "''", "'")
		}
	}
	if i := strings.Index(v, " #"); i >= 0 {
		v = strings.TrimSpace(v[:i])
	}
	return v
}

func closingQuote(v string) int {
	for i := 1; i < len(v); i++ {
		switch v[i] {
		case '\\':
			i++
		case '"':
			return i
		}
	}
	return -1
}

// list reads ["a","b"], [a, b], a block list ("- a" lines) or a single value.
func list(v string) []string {
	v = strings.TrimSpace(v)
	var out []string
	if strings.HasPrefix(v, "[") {
		if json.Unmarshal([]byte(v), &out) == nil {
			return out
		}
		inner := strings.TrimSuffix(strings.TrimPrefix(v, "["), "]")
		for _, part := range strings.Split(inner, ",") {
			if s := scalar(part); s != "" {
				out = append(out, s)
			}
		}
		return out
	}
	if strings.Contains(v, "\n") || strings.HasPrefix(v, "-") {
		for _, l := range strings.Split(v, "\n") {
			l = strings.TrimSpace(l)
			if strings.HasPrefix(l, "- ") {
				if s := scalar(l[2:]); s != "" {
					out = append(out, s)
				}
			}
		}
		return out
	}
	if s := scalar(v); s != "" {
		out = append(out, s)
	}
	return out
}

func parseTime(v string) *time.Time {
	if v == "" {
		return nil
	}
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05", "2006-01-02 15:04:05", "2006-01-02"} {
		if t, err := time.Parse(layout, v); err == nil {
			return &t
		}
	}
	return nil
}
