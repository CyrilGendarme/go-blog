package blog

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
)

// Meta is blog.json, written by the Hugo module from blog.yaml at every build
// (home output format "BlogMeta"): the Go side never parses YAML.
type Meta struct {
	Version       int        `json:"version"`
	Section       string     `json:"section"`
	DefaultLang   string     `json:"defaultLang"`
	Languages     []Language `json:"languages"`
	Categories    []Term     `json:"categories"`
	Authors       []Author   `json:"authors"`
	DefaultAuthor string     `json:"defaultAuthor"`
	API           MetaAPI    `json:"api"`
}

// Language of the site, with the blog's URL in it.
type Language struct {
	Lang    string `json:"lang"`
	Name    string `json:"name"`
	Prefix  string `json:"prefix"`
	BlogURL string `json:"blogURL"`
	Title   string `json:"title"`
}

// Term is a category, localized per language.
type Term struct {
	ID     string            `json:"id"`
	Parent string            `json:"parent,omitempty"`
	Title  map[string]string `json:"title"`
	URL    map[string]string `json:"url"`
}

// Author from blog.yaml.
type Author struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// MetaAPI is blog.yaml's api block.
type MetaAPI struct {
	RequireCategory    bool   `json:"requireCategory"`
	RequireImage       bool   `json:"requireImage"`
	RequireDescription bool   `json:"requireDescription"`
	AllowShortcodes    bool   `json:"allowShortcodes"`
	DefaultDraft       bool   `json:"defaultDraft"`
	UploadsDir         string `json:"uploadsDir"`
}

// LoadMeta reads blog.json from a Hugo publishDir (root or any language folder).
func LoadMeta(publicDir string) (*Meta, error) {
	candidates := []string{filepath.Join(publicDir, "blog.json")}
	more, _ := filepath.Glob(filepath.Join(publicDir, "*", "blog.json"))
	sort.Strings(more)
	candidates = append(candidates, more...)
	for _, c := range candidates {
		raw, err := os.ReadFile(c)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		var m Meta
		if err := json.Unmarshal(raw, &m); err != nil {
			return nil, fmt.Errorf("%s: %w", c, err)
		}
		return &m, nil
	}
	return nil, fmt.Errorf("blog.json not found in %s: build the site with the go-blog Hugo module first (outputs.home must include \"BlogMeta\")", publicDir)
}

func (m *Meta) langs() []string {
	var out []string
	if m.DefaultLang != "" {
		out = append(out, m.DefaultLang)
	}
	for _, l := range m.Languages {
		if l.Lang != m.DefaultLang {
			out = append(out, l.Lang)
		}
	}
	return out
}

func (m *Meta) categoryIDs() []string {
	out := make([]string, 0, len(m.Categories))
	for _, c := range m.Categories {
		out = append(out, c.ID)
	}
	return out
}

func (m *Meta) authorIDs() []string {
	out := make([]string, 0, len(m.Authors))
	for _, a := range m.Authors {
		out = append(out, a.ID)
	}
	return out
}
