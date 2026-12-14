package store

import (
	"os"
	"path/filepath"
	"testing"
)

func write(t *testing.T, root, rel, body string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestDirLayout(t *testing.T) {
	root := t.TempDir()
	write(t, root, "content/fr/blog/_index.md", "---\ntitle: Blog\n---\n")
	write(t, root, "content/fr/blog/a.md", "---\ntitle: A\ndate: 2026-01-01\n---\nx")
	write(t, root, "content/fr/blog/2025/b/index.md", "---\ntitle: B\ndate: 2025-01-01\n---\nx")
	write(t, root, "content/en/blog/a.md", "---\ntitle: A en\n---\nx")
	s := &Store{Root: root, Section: "blog", Languages: []string{"fr", "en"}}
	s.Detect()
	if s.Layout != LayoutDir {
		t.Fatal(s.Layout)
	}
	fr, err := s.List("fr")
	if err != nil || len(fr) != 2 || fr[0].Slug != "a" || fr[1].Slug != "b" || fr[1].Path != "content/fr/blog/2025/b/index.md" {
		t.Fatalf("%v %+v", err, fr)
	}
	all, _ := s.List("")
	if len(all) != 3 {
		t.Fatal(len(all))
	}
	p, _, err := s.Get("en", "a")
	if err != nil || p.Title != "A en" {
		t.Fatal(err, p)
	}
	if _, _, err := s.Get("en", "b"); err != ErrNotFound {
		t.Fatal(err)
	}
	np, _ := s.NewPath("en", "new-post")
	if np != filepath.Join(root, "content/en/blog/new-post.md") {
		t.Fatal(np)
	}
	if _, err := s.NewPath("en", "../x"); err == nil {
		t.Fatal("traversal")
	}
}

func TestSuffixLayout(t *testing.T) {
	root := t.TempDir()
	write(t, root, "content/blog/_index.md", "---\ntitle: Blog\n---\n")
	write(t, root, "content/blog/_index.fr.md", "---\ntitle: Blog\n---\n")
	write(t, root, "content/blog/hello.md", "---\ntitle: Hello\n---\nx")
	write(t, root, "content/blog/hello.fr.md", "---\ntitle: Bonjour\n---\nx")
	write(t, root, "content/blog/only-fr.fr.md", "---\ntitle: FR\n---\nx")
	write(t, root, "content/blog/category/culture/_index.fr.md", "---\ntitle: C\n---\n")
	s := &Store{Root: root, Section: "blog", Languages: []string{"en", "fr"}}
	s.Detect()
	if s.Layout != LayoutSuffix {
		t.Fatal(s.Layout)
	}
	en, _ := s.List("en")
	fr, _ := s.List("fr")
	if len(en) != 1 || len(fr) != 2 {
		t.Fatalf("%d %d", len(en), len(fr))
	}
	p, _, _ := s.Get("fr", "hello")
	if p.Title != "Bonjour" || p.Path != "content/blog/hello.fr.md" {
		t.Fatal(p)
	}
	a, _ := s.NewPath("en", "x")
	b, _ := s.NewPath("fr", "x")
	if filepath.Base(a) != "x.md" || filepath.Base(b) != "x.fr.md" {
		t.Fatal(a, b)
	}
}

func TestSnapshot(t *testing.T) {
	root := t.TempDir()
	p := filepath.Join(root, "a", "b.md")
	s, _ := Take(p)
	WriteAtomic(p, []byte("new"))
	if err := s.Restore(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(p); !os.IsNotExist(err) {
		t.Fatal("should be removed")
	}
	WriteAtomic(p, []byte("one"))
	s, _ = Take(p)
	WriteAtomic(p, []byte("two"))
	s.Restore()
	if b, _ := os.ReadFile(p); string(b) != "one" {
		t.Fatal(string(b))
	}
}
