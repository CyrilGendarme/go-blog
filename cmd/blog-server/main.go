// Command blog-server serves the go-blog posting API for one Hugo site and
// rebuilds the site after each change.
//
//	hugo --gc --minify   # once: writes public/blog.json from data/blog.yaml
//	BLOG_API_KEYS_DIR=/etc/go-blog/keys blog-server -site /srv/example -addr 127.0.0.1:8090
//
// Put it behind the site's reverse proxy (location /api/blog/ → 127.0.0.1:8090),
// or mount blog.New(...).Handler in the site's own Go server (go-shop).
// Environment: BLOG_API_KEYS_DIR (Ed25519 public keys, <id>.pem),
// BLOG_API_TOKEN_SHA256 (comma-separated SHA-256 of bearer tokens), HUGO_BIN,
// BLOG_HUGO_ARGS (default "--gc --minify --cleanDestinationDir"), ADDR.
package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	blog "github.com/CyrilGendarme/go-blog"
	"github.com/CyrilGendarme/go-blog/hugobuild"
)

func main() {
	site := flag.String("site", env("SITE_DIR", "."), "Hugo site source directory")
	public := flag.String("public", env("PUBLIC_DIR", ""), "Hugo publishDir (default <site>/public)")
	addr := flag.String("addr", env("ADDR", "127.0.0.1:8090"), "listen address")
	prefix := flag.String("prefix", "/api/blog", "API URL prefix")
	keys := flag.String("keys", os.Getenv("BLOG_API_KEYS_DIR"), "directory of Ed25519 public keys (<id>.pem)")
	langs := flag.String("langs", "", "languages, default first (default: from blog.json)")
	static := flag.Bool("static", false, "also serve the built site (for a site without another server)")
	initial := flag.Bool("build", true, "build the site at start")
	flag.Parse()

	builder := &hugobuild.Builder{Dir: *site}
	if a := os.Getenv("BLOG_HUGO_ARGS"); a != "" {
		builder.Args = strings.Fields(a)
	}
	if *initial {
		if err := builder.Build(nilCtx()); err != nil {
			log.Printf("initial build: %v", err)
		}
	}
	b, err := blog.New(blog.Config{
		SiteDir:     *site,
		PublicDir:   *public,
		Prefix:      *prefix,
		Languages:   split(*langs),
		KeysDir:     *keys,
		TokenHashes: split(os.Getenv("BLOG_API_TOKEN_SHA256")),
		Build:       builder.Build,
	})
	if err != nil {
		log.Fatal(err)
	}
	b.Start()

	mux := http.NewServeMux()
	mux.Handle(strings.TrimRight(*prefix, "/")+"/", b.Handler)
	if *static {
		dir := *public
		if dir == "" {
			dir = strings.TrimRight(*site, "/") + "/public"
		}
		mux.Handle("/", http.FileServer(http.Dir(dir)))
	}
	if host, _, err := net.SplitHostPort(*addr); err == nil {
		if ip := net.ParseIP(host); host == "" || ip == nil || !ip.IsLoopback() {
			log.Printf("warning: listening on %s; prefer 127.0.0.1 behind a TLS reverse proxy", *addr)
		}
	}
	srv := &http.Server{
		Addr:              *addr,
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       60 * time.Second,
		WriteTimeout:      5 * time.Minute, // a request waits for the Hugo build
		IdleTimeout:       90 * time.Second,
		MaxHeaderBytes:    32 << 10,
	}
	log.Printf("go-blog: %s, languages %v, layout %s, listening on %s", b.Store.Section, b.Store.Languages, b.Store.Layout, *addr)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func split(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func nilCtx() context.Context { return context.Background() }
