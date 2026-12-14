// Package store reads and writes blog posts as Hugo content files, in either
// of Hugo's multilingual layouts:
//
//	dir     content/<lang>/<section>/<slug>.md       (contentDir per language)
//	suffix  content/<section>/<slug>.<lang>.md       (default language: <slug>.md)
//
// Page bundles (<slug>/index.md, <slug>/index.<lang>.md) are read and updated
// in place. The store does no locking: the caller serialises writes.
package store

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/CyrilGendarme/go-blog/post"
)

// ErrNotFound: no post with that language and slug.
var ErrNotFound = errors.New("post not found")

// ErrExists: a post with that language and slug already exists.
var ErrExists = errors.New("post already exists")

// Layout of the multilingual content.
type Layout string

const (
	LayoutDir    Layout = "dir"
	LayoutSuffix Layout = "suffix"
)

// Store is the blog section of one Hugo site.
type Store struct {
	Root        string   // site source directory (holds hugo.toml)
	Section     string   // content section of the posts, e.g. "blog"
	Languages   []string // site languages; the first is the default unless DefaultLang is set
	DefaultLang string
	Layout      Layout            // "" = Detect
	ContentDirs map[string]string // dir layout: lang → content dir relative to Root (default content/<lang>)
	ContentDir  string            // suffix layout: default "content"
}

// Detect picks the layout: dir when content/<lang>/ exists for a language.
func (s *Store) Detect() {
	if s.DefaultLang == "" && len(s.Languages) > 0 {
		s.DefaultLang = s.Languages[0]
	}
	if s.ContentDir == "" {
		s.ContentDir = "content"
	}
	if s.Layout != "" {
		return
	}
	s.Layout = LayoutSuffix
	if len(s.ContentDirs) > 0 {
		s.Layout = LayoutDir
		return
	}
	for _, l := range s.Languages {
		if st, err := os.Stat(filepath.Join(s.Root, s.ContentDir, l)); err == nil && st.IsDir() {
			s.Layout = LayoutDir
			return
		}
	}
}

// SectionDir is the directory holding the posts of lang.
func (s *Store) SectionDir(lang string) string {
	if s.Layout == LayoutDir {
		dir := s.ContentDirs[lang]
		if dir == "" {
			dir = filepath.Join(s.ContentDir, lang)
		}
		return filepath.Join(s.Root, dir, filepath.FromSlash(s.Section))
	}
	return filepath.Join(s.Root, s.ContentDir, filepath.FromSlash(s.Section))
}

// fileLang returns the language and slug of a content file name, or ok=false.
func (s *Store) fileLang(dirLang, name string) (lang, slug string, ok bool) {
	if !strings.HasSuffix(name, ".md") || strings.HasPrefix(name, "_index") || strings.HasPrefix(name, ".") {
		return "", "", false
	}
	base := strings.TrimSuffix(name, ".md")
	if i := strings.LastIndexByte(base, '.'); i > 0 {
		l := base[i+1:]
		for _, known := range s.Languages {
			if l == known {
				if s.Layout == LayoutDir && l != dirLang {
					return "", "", false
				}
				return l, base[:i], true
			}
		}
	}
	if s.Layout == LayoutDir {
		return dirLang, base, true
	}
	return s.DefaultLang, base, true
}

type found struct {
	lang, slug, path string
}

// walk lists every post file of lang ("" = every language).
func (s *Store) walk(lang string) ([]found, error) {
	var out []found
	dirs := map[string]string{} // dir → its language (dir layout)
	if s.Layout == LayoutDir {
		for _, l := range s.Languages {
			if lang == "" || l == lang {
				dirs[s.SectionDir(l)] = l
			}
		}
	} else {
		dirs[s.SectionDir("")] = ""
	}
	for root, dirLang := range dirs {
		err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				if errors.Is(err, fs.ErrNotExist) {
					return nil
				}
				return err
			}
			if d.IsDir() || d.Type()&fs.ModeSymlink != 0 {
				return nil
			}
			name := d.Name()
			// bundle: <slug>/index[.<lang>].md
			if strings.HasPrefix(name, "index.") || name == "index.md" {
				l, _, ok := s.fileLang(dirLang, name)
				if !ok {
					return nil
				}
				slug := filepath.Base(filepath.Dir(p))
				if filepath.Dir(p) == root {
					return nil
				}
				if lang == "" || l == lang {
					out = append(out, found{l, slug, p})
				}
				return nil
			}
			l, slug, ok := s.fileLang(dirLang, name)
			if ok && (lang == "" || l == lang) {
				out = append(out, found{l, slug, p})
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (s *Store) read(f found) (*post.Post, *post.Document, error) {
	raw, err := os.ReadFile(f.path)
	if err != nil {
		return nil, nil, err
	}
	doc := post.Parse(raw)
	p := doc.Post()
	p.Lang, p.Slug = f.lang, f.slug
	if rel, err := filepath.Rel(s.Root, f.path); err == nil {
		p.Path = filepath.ToSlash(rel)
	}
	return p, doc, nil
}

// List returns the posts of lang ("" = all), newest first.
func (s *Store) List(lang string) ([]*post.Post, error) {
	files, err := s.walk(lang)
	if err != nil {
		return nil, err
	}
	var out []*post.Post
	for _, f := range files {
		p, _, err := s.read(f)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i].Date, out[j].Date
		switch {
		case a == nil && b == nil:
			return out[i].Slug < out[j].Slug
		case a == nil:
			return false
		case b == nil:
			return true
		}
		return a.After(*b)
	})
	return out, nil
}

func (s *Store) find(lang, slug string) (found, error) {
	if !post.ValidSlug(slug) && !validLooseSlug(slug) {
		return found{}, ErrNotFound
	}
	files, err := s.walk(lang)
	if err != nil {
		return found{}, err
	}
	for _, f := range files {
		if f.slug == slug {
			return f, nil
		}
	}
	return found{}, ErrNotFound
}

// validLooseSlug accepts hand-made file names (upper case, underscores) for
// reading and deleting, never for creating.
func validLooseSlug(s string) bool {
	if s == "" || len(s) > 160 || strings.ContainsAny(s, `/\:*?"<>|`) || strings.HasPrefix(s, ".") {
		return false
	}
	return !strings.Contains(s, "..")
}

// Get returns one post with its parsed file.
func (s *Store) Get(lang, slug string) (*post.Post, *post.Document, error) {
	f, err := s.find(lang, slug)
	if err != nil {
		return nil, nil, err
	}
	return s.read(f)
}

// NewPath is where a new post of lang/slug is written.
func (s *Store) NewPath(lang, slug string) (string, error) {
	if !post.ValidSlug(slug) {
		return "", fmt.Errorf("%w: invalid slug", post.ErrInvalid)
	}
	dir := s.SectionDir(lang)
	name := slug + ".md"
	if s.Layout == LayoutSuffix && lang != s.DefaultLang {
		name = slug + "." + lang + ".md"
	}
	p := filepath.Join(dir, name)
	if !within(dir, p) {
		return "", fmt.Errorf("%w: invalid path", post.ErrInvalid)
	}
	return p, nil
}

// Path returns the file of an existing post.
func (s *Store) Path(lang, slug string) (string, error) {
	f, err := s.find(lang, slug)
	return f.path, err
}

// Exists reports whether lang/slug is taken (also as a file name in another
// language of the suffix layout, which would make Hugo link them).
func (s *Store) Exists(lang, slug string) bool {
	_, err := s.find(lang, slug)
	return err == nil
}

func within(dir, p string) bool {
	rel, err := filepath.Rel(dir, p)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

// Within reports whether p is inside the site root (for callers that build paths).
func (s *Store) Within(p string) bool { return within(s.Root, p) }
