package post

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestSlugify(t *testing.T) {
	for in, want := range map[string]string{
		"Été à Bruxelles !":        "ete-a-bruxelles",
		"  Hello,   World  ":       "hello-world",
		"Straße & Œuvre":           "strasse-oeuvre",
		"Rave culture: 1990–2026":  "rave-culture-1990-2026",
		"Gdańsk, Łódź":             "gdansk-lodz",
		"日本語":                      "日本語",
		strings.Repeat("abc ", 40): strings.TrimSuffix(strings.Repeat("abc-", 20), "-"),
	} {
		if got := Slugify(in); got != want {
			t.Errorf("Slugify(%q) = %q, want %q", in, got, want)
		}
		if !ValidSlug(Slugify(in)) {
			t.Errorf("Slugify(%q) not valid", in)
		}
	}
	for _, bad := range []string{"", "../x", "a/b", "A", "a--b", "-a", "a.md", "a b"} {
		if ValidSlug(bad) {
			t.Errorf("ValidSlug(%q) = true", bad)
		}
	}
}

func TestNormalize(t *testing.T) {
	r := Rules{Languages: []string{"fr", "en"}, Categories: []string{"news", "tips"}, Authors: []string{"cyril"}}
	p := &Post{Lang: "FR", Title: " Bonjour ", Body: "Texte\r\n", Categories: []string{"news", "news", " "}, Tags: []string{"Lin", "lin", ""}}
	if err := p.Normalize(r); err != nil {
		t.Fatal(err)
	}
	if p.Lang != "fr" || p.Slug != "bonjour" || p.Body != "Texte" || len(p.Categories) != 1 || len(p.Tags) != 1 || p.Tags[0] != "lin" {
		t.Fatalf("%+v", p)
	}
	bad := []Post{
		{Lang: "de", Title: "x", Body: "x"},
		{Lang: "fr", Title: "", Body: "x"},
		{Lang: "fr", Title: "x", Body: ""},
		{Lang: "fr", Title: "x", Body: "x", Slug: "../etc"},
		{Lang: "fr", Title: "x", Body: "x", Categories: []string{"nope"}},
		{Lang: "fr", Title: "x", Body: "x", Author: "someone"},
		{Lang: "fr", Title: "x", Body: "x", Image: "javascript:alert(1)"},
		{Lang: "fr", Title: "x", Body: "x", Image: "//evil.example/x.png"},
		{Lang: "fr", Title: "x", Body: "x", Image: "http://insecure.example/x.png"},
		{Lang: "fr", Title: "x", Body: `{{< readfile "/etc/passwd" >}}`},
		{Lang: "fr", Title: "two\nlines", Body: "x"},
		{Lang: "fr", Title: "x", Body: "x", Tags: []string{"a/b"}},
	}
	for i, b := range bad {
		if err := b.Normalize(r); !errors.Is(err, ErrInvalid) {
			t.Errorf("%d: %v", i, err)
		}
	}
	r.RequireCategory = true
	if err := (&Post{Lang: "fr", Title: "x", Body: "x"}).Normalize(r); err == nil {
		t.Error("category should be required")
	}
}

const handMade = `---
title: "Exemple 2"
slug: "exemple-2"
date: 2024-04-02
categories: ["culture-rave"]
# Placeholder post carried over from WordPress.
draft: true
aliases:
  - /old/url/
  - /other/
cover:
  image: x.png
---
text blablabla
`

func TestDocumentRoundTrip(t *testing.T) {
	d := Parse([]byte(handMade))
	p := d.Post()
	if p.Title != "Exemple 2" || !p.Draft || p.Date == nil || p.Date.Year() != 2024 || len(p.Categories) != 1 || p.Categories[0] != "culture-rave" || p.Body != "text blablabla" {
		t.Fatalf("%+v", p)
	}
	p.Draft = false
	p.Title = `New "title": yes`
	p.Body = "---\nnew body\n"
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	p.Lastmod = &now
	if err := d.Apply(p); err != nil {
		t.Fatal(err)
	}
	out := string(d.Render())
	for _, want := range []string{
		`title: "New \"title\": yes"`, `slug: "exemple-2"`, "aliases:\n  - /old/url/\n  - /other/\n",
		"cover:\n  image: x.png\n", `blogCategories: ["culture-rave"]`, `lastmod: "2026-01-02T03:04:05Z"`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
	if strings.Contains(out, "draft") || strings.Contains(out, "\ncategories:") {
		t.Errorf("draft/categories should be gone:\n%s", out)
	}
	// reads back the same
	q := Parse([]byte(out)).Post()
	if q.Title != p.Title || q.Draft || q.Body != "---\nnew body" || q.Lastmod == nil {
		t.Fatalf("%+v", q)
	}
}

func TestTOMLIsReadOnly(t *testing.T) {
	d := Parse([]byte("+++\ntitle = \"Hi\"\ntags = [\"a\", \"b\"]\ndraft = true\n+++\nbody\n"))
	p := d.Post()
	if p.Title != "Hi" || len(p.Tags) != 2 || !p.Draft || p.Body != "body" {
		t.Fatalf("%+v", p)
	}
	if err := d.Apply(p); !errors.Is(err, ErrFormat) {
		t.Fatal(err)
	}
}

func TestBlockListAndQuotes(t *testing.T) {
	d := Parse([]byte("---\ntitle: 'It''s here' # comment\ntags:\n  - one\n  - \"two\"\n---\nx"))
	p := d.Post()
	if p.Title != "It's here" || len(p.Tags) != 2 || p.Tags[1] != "two" {
		t.Fatalf("%+v", p)
	}
}
