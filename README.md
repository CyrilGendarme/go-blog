# go-blog

A reusable blog for multilingual Hugo sites, with a posting API in Go. It includes:

* a Hugo module: blog home, post page, category pages, pagination, related posts, share links, author box, table of contents, Open Graph and JSON-LD `BlogPosting`, RSS, and strings in 13 languages
* a Go API to create, edit and delete posts and upload images, from a script, an AI writer, Node-RED or the command line. The site is rebuilt after each change.

Everything is configured in one file, `blog.yaml`. Posts stay plain Hugo Markdown files: you can still edit them by hand or keep them in git.

```
git clone git@github.com:CyrilGendarme/go-blog.git
cd go-blog/exampleSite && hugo server        # http://localhost:1313/fr/blog/
```

| Part | Import path | What it gives a site |
|---|---|---|
| Hugo module | `github.com/CyrilGendarme/go-blog/hugo` | Templates, partials, `blog.css`, `blog.js`, category pages generated from `blog.yaml`, i18n, `blog.json`. |
| Go package | `github.com/CyrilGendarme/go-blog` | One `http.Handler`: the posting API (`/api/blog/…`). |
| `cmd/blog-server` | | The API on its own, behind the site's reverse proxy. |
| `cmd/blog-client`, `client/`, `clients/python/` | | Clients: key generation, publishing a Markdown file, image upload. |

The Go side uses the standard library only (Go ≥ 1.21). The Hugo module needs Hugo ≥ 0.153 (tested with 0.172.3).

## 1. Add the blog to a site

`hugo.toml`:

```toml
[outputs]
  home = ["HTML", "RSS", "BlogMeta"]    # BlogMeta writes blog.json for the API

[module]
  # local development: paths are relative to the site's themes/ folder
  replacements = "github.com/CyrilGendarme/go-blog/hugo -> ../../../ProjetsIT/go-blog/hugo"
  [[module.imports]]
    path = "github.com/CyrilGendarme/go-blog/hugo"
```

It works next to go-shop: both modules can be imported. Add `"Catalog"` to `outputs.home` as well.

In the site's `baseof.html`:

```go-html-template
<head>
  …
  {{ partial "blog/head.html" . }}     {{/* CSS, RSS link, og:article tags, JSON-LD on blog pages */}}
</head>
<body>
  … <main>{{ block "main" . }}{{ end }}</main> …
  {{ partial "blog/script.html" . }}   {{/* copy-link button */}}
</body>
```

The posts go in the section named in `blog.yaml` (default `blog`). Both of Hugo's multilingual layouts work:

| Layout | Files | Detected when |
|---|---|---|
| dir | `content/fr/blog/my-post.md`, `content/en/blog/my-post.md` | `content/<lang>/` exists (e.g. galleryminimalist) |
| suffix | `content/blog/my-post.md` (default language), `content/blog/my-post.fr.md` | otherwise (e.g. graphein) |

Page bundles (`my-post/index.md`) are read and updated too. Add `_index.md` to the section in each language to give the blog home its title and intro text.

## 2. `data/blog.yaml`

Every text value can be a single string, or one string per language (`{fr: …, en: …}`). See [exampleSite/data/blog.yaml](exampleSite/data/blog.yaml).

| Key | Default | |
|---|---|---|
| `section` | `blog` | The content section holding the posts. |
| `slug` | `section` | The blog's URL segment per language. It is used to build category URLs, so it must match the section's real URL. |
| `title`, `description` | `Blog` | The blog home's title and intro text, used when `_index.md` has none. |
| `perPage` | `9` | Posts per page on the blog home and the category pages. |
| `categoryBase` | `""` | `""` gives `/fr/blog/<category>/`. `category` gives `/fr/blog/category/<category>/` (WordPress style). |
| `categories` | `[]` | `{id, title, slug, description, image, parent, url}`. One page per category and language is generated. |
| `authors`, `defaultAuthor` | | `{id, name, url, image, bio}`. Shown in the post meta, the author box and JSON-LD. |
| `show.*` | all on | `readingTime`, `author`, `date`, `updated`, `categories`, `tags`, `share`, `image`, `prevNext`, `toc`, and `related` (a number of posts, 0 = off). |
| `share` | `[facebook, x, linkedin, whatsapp, bluesky, email, copy]` | Plain links with no tracking script. `telegram` and `reddit` are also available. |
| `dateFormat` | `:date_long` | Localized by Hugo. |
| `image` | `{width: 1200, height: 630}` | Bundle and asset images are cropped to this size. |
| `head.*` | all on | `css`, `rss`, `openGraph`, `jsonLD`. |
| `publisher` | site title | `{name, logo}`, used in JSON-LD. |
| `api.*` | | Rules for the API: `requireCategory`, `requireImage`, `requireDescription`, `allowShortcodes`, `defaultDraft`, `uploadsDir` (`uploads/blog`, under `static/`). |

### Post front matter

```yaml
title: "Why we wash linen"
description: "Lead text, card excerpt and meta description"
date: 2026-11-20T09:00:00Z      # in the future = scheduled (the API rebuilds at that time)
lastmod: …                       # set by the API on each update
draft: false
featured: true                  # wide first card on the blog home
image: /uploads/blog/….jpg      # site path, HTTPS URL, page-bundle resource or asset
imageAlt: "…"
author: cyril
blogCategories: [atelier, conseils]   # ids from blog.yaml (older posts may use categories:)
tags: [linen]
translationKey: washed-linen    # links the versions of a post across languages
toc: true                        # per post
```

### Templates and partials

The module gives these templates: `layouts/blog/section.html` (blog home), `blog/page.html` (post) and `blog/category.html`. To change one, add a file with the same path to the site. A site's own `layouts/blog/single.html` or `list.html` (graphein has them) takes precedence over the module's.

You can also use these partials in your own templates (all under `blog/`):

| Partial | |
|---|---|
| `posts.html` (dict `category` `tag` `author` `featured` `exclude` `limit`) | The posts of the current language, newest first. Returns Pages. |
| `post-list.html` (dict `context` `pages` [`paginate` false]) | A paginated grid of posts. |
| `post-card.html`, `post-meta.html`, `categories.html`, `tags.html`, `share.html`, `author-box.html`, `related.html`, `prev-next.html`, `toc.html`, `breadcrumbs.html`, `category-nav.html` | The building blocks of the pages. |
| `latest.html` (dict `limit` `category` `title`) | A "latest posts" block for a home page. |
| `section.html`, `title.html`, `category.html` "id" | Look up the blog page, its title, or a category page. |
| `schema.html` | Returns the JSON-LD dict, to merge into the site's own `@graph`. Then set `head.jsonLD: false`. |
| `config.html`, `t.html` | The merged configuration, and a localized value. |

The CSS uses `.blog-*` classes and custom properties (`--blog-accent`, `--blog-gap`, `--blog-radius`…). To style the blog entirely yourself, set `head.css: false`.

## 3. The posting API

```
GET    /api/blog/meta                       languages, categories, authors, scheduled build
GET    /api/blog/posts?lang=&category=&tag=&status=all|published|draft|scheduled&limit=&offset=
POST   /api/blog/posts                      create → 201, Location, ETag
GET    /api/blog/posts/<lang>/<slug>        one post with its body, ETag
PATCH  /api/blog/posts/<lang>/<slug>        change only the fields sent (PUT does the same); optional If-Match
DELETE /api/blog/posts/<lang>/<slug>
POST   /api/blog/images                     multipart "file" (or the raw image) → {"url": "/uploads/blog/<hash>.jpg"}
POST   /api/blog/build                      rebuild now
```

The JSON body of a post:

```json
{
  "lang": "fr",
  "slug": "optional, made from the title",
  "title": "Nos nouvelles teintures",
  "description": "…",
  "body": "Markdown…",
  "date": "2026-12-20T08:00:00Z",
  "draft": false, "featured": false,
  "image": "/uploads/blog/….png", "imageAlt": "…",
  "author": "cyril",
  "categories": ["atelier"], "tags": ["teinture"],
  "translationOf": {"lang": "en", "slug": "our-new-dyes"}
}
```

* `translationOf` (for a new post) links it to an existing post in another language. It gives the new post that post's `translationKey`, and writes the key into the existing post if it had none. Hugo then shows them as translations of each other.
* Changing `slug` in a PATCH renames the file.
* Every change is written to the file, then Hugo runs. **If the build fails, the change is undone and the site is rebuilt as before**, and the API answers 500 with Hugo's message.
* A post dated in the future is published by a rebuild at that date: the server schedules it.
* Validation: the language must be one of the site's, the category must be declared, the slug must be safe, and the URLs must be HTTPS or site paths. Hugo shortcodes in the body are refused unless `api.allowShortcodes` is set. Unknown JSON fields are refused. Hugo's default renderer does not output raw HTML from Markdown; keep `markup.goldmark.renderer.unsafe = false`.
* Posts with TOML or JSON front matter can be read but not edited (409). Posts with YAML front matter keep their other keys (`slug`, `aliases`, `url`, custom params) and comments when edited.
* Images: PNG, JPEG, GIF, WebP or AVIF, 10 MB at most. The file is named by its SHA-256, saved in `static/uploads/blog/`, and copied to `public/` so it is served before the next build.

### Security

Every request needs credentials. There are two methods:

1. **Ed25519 signatures (recommended).** The server only holds public keys: one `<key-id>.pem` per client in `BLOG_API_KEYS_DIR`. The directory is read on every request, so adding or removing a file grants or revokes access without a restart. The client signs `go-blog-v1\nMETHOD\nREQUEST-URI\nTIMESTAMP\nsha256(body)` and sends `X-Blog-Key-Id`, `X-Blog-Timestamp` and `X-Blog-Signature`. A signature is valid for 5 minutes and only once (replays are refused). It covers the method, the path, the query and the body. This is the same scheme as popuri-content, with a different prefix.
2. **Bearer tokens**, for tools that can't sign (Node-RED, n8n, curl). The server stores only the token's SHA-256 (`BLOG_API_TOKEN_SHA256`, comma-separated). Tokens are accepted only over HTTPS: either TLS to the server, or `X-Forwarded-Proto: https` from a reverse proxy on the same machine.

After 10 failed attempts in a minute from the same IP address, further requests are refused for one minute. Responses are `no-store`.

### Run it

```bash
go run ./cmd/blog-client keygen -id writer        # writer.key (secret, client side) + writer.pem
mkdir -p /etc/go-blog/keys && cp writer.pem /etc/go-blog/keys/

cd /srv/my-site && hugo --gc --minify              # first build: writes public/blog.json
BLOG_API_KEYS_DIR=/etc/go-blog/keys blog-server -site /srv/my-site -addr 127.0.0.1:8090
```

Nginx:

```nginx
location /api/blog/ {
    proxy_pass http://127.0.0.1:8090;
    proxy_set_header X-Forwarded-Proto $scheme;
    proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
    proxy_read_timeout 300s;          # a write waits for the Hugo build
    client_max_body_size 12m;         # images
}
```

The server's user needs write access to `content/`, `static/uploads/blog/` and `public/`. It also needs `hugo` (`HUGO_BIN`). The default build arguments are `--gc --minify --cleanDestinationDir`, so deleted posts disappear from `public/`. Change them with `BLOG_HUGO_ARGS`.

#### Inside a go-shop (or any Go) server

```go
b, err := blog.New(blog.Config{
    SiteDir: ".", PublicDir: "public",
    KeysDir: os.Getenv("BLOG_API_KEYS_DIR"),
    // Build defaults to running hugo in SiteDir
})
if err != nil { log.Fatal(err) }
b.Start() // schedules builds for posts dated in the future

mux := http.NewServeMux()
mux.Handle("/api/blog/", b.Handler)
mux.Handle("/", shopServer.Handler)
```

Note: go-shop reads `catalog.json` once at start, so a blog rebuild does not change the shop.

### Clients

```bash
export BLOG_API_URL=https://www.example.com/api/blog BLOG_KEY_ID=writer BLOG_KEY_FILE=~/writer.key
blog-client publish article.md -lang fr      # YAML front matter + body; uploads a local "image"; updates if the post exists
blog-client list -lang fr -status scheduled
blog-client get fr my-post
blog-client upload photo.jpg
blog-client delete fr my-post
blog-client token                            # a random bearer token + its SHA-256 for the server
```

In Go, use `client.FromKeyFile(url, "writer", "writer.key")` and then `Create`, `Get`, `Update`, `Delete`, `List`, `UploadImage`. In Python, see `clients/python/go_blog_client.py` (needs `cryptography`).

## Layout

```
blog.go, api.go, images.go, meta.go   the API (package blog)
post/        Post, validation, slugs, front matter read/write (keeps unknown keys)
store/       content files in both multilingual layouts, atomic writes, undo
auth/        Ed25519 signatures, bearer tokens, rate limit
hugobuild/   Hugo runner and scheduler
client/      Go client
cmd/         blog-server, blog-client
clients/python/
hugo/        the Hugo module
exampleSite/ FR/EN example, also used by the tests
```

Tests: `go test ./...`.

## Not done yet

* No web admin page: posts are written through the API or by hand.
* No comments. A third-party embed can go in the site's `layouts/blog/page.html`.
* Tag pages: tags link to Hugo's own `tags` taxonomy pages when the site enables them, and are plain text otherwise.
