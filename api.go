package blog

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/CyrilGendarme/go-blog/auth"
	"github.com/CyrilGendarme/go-blog/post"
)

const maxJSONBytes = 1 << 20

func (b *Blog) routes() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Cache-Control", "no-store")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
		h.Set("Referrer-Policy", "no-referrer")

		rest, ok := strings.CutPrefix(r.URL.Path, b.cfg.Prefix)
		if !ok || (rest != "" && !strings.HasPrefix(rest, "/")) {
			writeError(w, http.StatusNotFound, "not found")
			return
		}
		rest = strings.Trim(rest, "/")

		limit := int64(maxJSONBytes)
		if rest == "images" {
			limit = b.cfg.MaxImageBytes + 64<<10
		}
		r.Body = http.MaxBytesReader(w, r.Body, limit)
		body, err := io.ReadAll(r.Body)
		if err != nil {
			writeError(w, http.StatusRequestEntityTooLarge, "request body is too large")
			return
		}
		client, err := b.verifier.Verify(r, body)
		if err != nil {
			b.log.Printf("rejected %s %s from %s: %v", r.Method, r.URL.Path, r.RemoteAddr, err)
			status := http.StatusUnauthorized
			if strings.Contains(err.Error(), "too many") {
				status = http.StatusTooManyRequests
			}
			writeError(w, status, err.Error())
			return
		}
		ctx := context.WithValue(r.Context(), clientKey{}, client)
		r = r.WithContext(ctx)

		parts := strings.Split(rest, "/")
		switch {
		case rest == "meta" && r.Method == http.MethodGet:
			b.handleMeta(w)
		case rest == "posts" && r.Method == http.MethodGet:
			b.handleList(w, r)
		case rest == "posts" && r.Method == http.MethodPost:
			b.handleCreate(w, r, body)
		case len(parts) == 3 && parts[0] == "posts":
			lang, err1 := url.PathUnescape(parts[1])
			slug, err2 := url.PathUnescape(parts[2])
			if err1 != nil || err2 != nil {
				writeError(w, http.StatusBadRequest, "bad post reference")
				return
			}
			switch r.Method {
			case http.MethodGet:
				b.handleGet(w, lang, slug)
			case http.MethodPatch, http.MethodPut:
				b.handleUpdate(w, r, lang, slug, body)
			case http.MethodDelete:
				if err := b.Delete(r.Context(), lang, slug, r.Header.Get("If-Match")); err != nil {
					b.writeErr(w, err)
					return
				}
				b.log.Printf("%s deleted %s/%s", client, lang, slug)
				w.WriteHeader(http.StatusNoContent)
			default:
				writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			}
		case rest == "images" && r.Method == http.MethodPost:
			b.handleImage(w, r, body)
		case rest == "build" && r.Method == http.MethodPost:
			if err := b.Rebuild(r.Context()); err != nil {
				b.writeErr(w, err)
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"built": true})
		default:
			writeError(w, http.StatusNotFound, "not found")
		}
	})
}

type clientKey struct{}

// Client returns the authenticated client (key id or "token") of a request.
func Client(ctx context.Context) string {
	s, _ := ctx.Value(clientKey{}).(string)
	return s
}

func (b *Blog) handleMeta(w http.ResponseWriter) {
	m := *b.Meta
	if m.Section == "" {
		m.Section = b.Store.Section
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"meta": m, "languages": b.cfg.Languages, "layout": b.Store.Layout,
		"scheduledBuild": nullTime(b.sched.Pending()),
	})
}

func nullTime(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return t.UTC()
}

func (b *Blog) handleList(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	lang := q.Get("lang")
	if lang != "" && !post.ValidLang(lang) {
		writeError(w, http.StatusBadRequest, "bad lang")
		return
	}
	posts, err := b.Store.List(lang)
	if err != nil {
		b.writeErr(w, err)
		return
	}
	cat, tag, status, key := q.Get("category"), strings.ToLower(q.Get("tag")), q.Get("status"), q.Get("translationKey")
	now := b.cfg.Now()
	var out []*post.Post
	for _, p := range posts {
		if cat != "" && !has(p.Categories, cat) || tag != "" && !has(p.Tags, tag) || key != "" && p.TranslationKey != key {
			continue
		}
		switch status {
		case "", "all":
		case "published":
			if !p.Published(now) {
				continue
			}
		case "draft":
			if !p.Draft {
				continue
			}
		case "scheduled":
			if p.Draft || p.Date == nil || !p.Date.After(now) {
				continue
			}
		default:
			writeError(w, http.StatusBadRequest, "status must be all, published, draft or scheduled")
			return
		}
		out = append(out, p.Summary())
	}
	total := len(out)
	offset, _ := strconv.Atoi(q.Get("offset"))
	limit, _ := strconv.Atoi(q.Get("limit"))
	if offset < 0 {
		offset = 0
	}
	if offset > len(out) {
		offset = len(out)
	}
	out = out[offset:]
	if limit > 0 && limit < len(out) {
		out = out[:limit]
	}
	if out == nil {
		out = []*post.Post{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"total": total, "posts": out})
}

func has(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func (b *Blog) handleGet(w http.ResponseWriter, lang, slug string) {
	p, tag, err := b.Get(lang, slug)
	if err != nil {
		b.writeErr(w, err)
		return
	}
	w.Header().Set("ETag", tag)
	writeJSON(w, http.StatusOK, p)
}

func decodeInput(w http.ResponseWriter, r *http.Request, body []byte) (Input, bool) {
	var in Input
	mt := strings.TrimSpace(strings.SplitN(r.Header.Get("Content-Type"), ";", 2)[0])
	if mt != "application/json" {
		writeError(w, http.StatusUnsupportedMediaType, "Content-Type must be application/json")
		return in, false
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return in, false
	}
	if dec.More() {
		writeError(w, http.StatusBadRequest, "send one JSON object")
		return in, false
	}
	return in, true
}

func (b *Blog) handleCreate(w http.ResponseWriter, r *http.Request, body []byte) {
	in, ok := decodeInput(w, r, body)
	if !ok {
		return
	}
	p, err := b.Create(r.Context(), in)
	if err != nil {
		b.writeErr(w, err)
		return
	}
	b.log.Printf("%s created %s/%s", Client(r.Context()), p.Lang, p.Slug)
	w.Header().Set("Location", b.cfg.Prefix+"/posts/"+p.Lang+"/"+url.PathEscape(p.Slug))
	w.Header().Set("ETag", etagOf(b, p))
	writeJSON(w, http.StatusCreated, p)
}

func etagOf(b *Blog, p *post.Post) string {
	_, tag, _ := b.Get(p.Lang, p.Slug)
	return tag
}

func (b *Blog) handleUpdate(w http.ResponseWriter, r *http.Request, lang, slug string, body []byte) {
	in, ok := decodeInput(w, r, body)
	if !ok {
		return
	}
	p, err := b.Update(r.Context(), lang, slug, in, r.Header.Get("If-Match"))
	if err != nil {
		b.writeErr(w, err)
		return
	}
	b.log.Printf("%s updated %s/%s", Client(r.Context()), p.Lang, p.Slug)
	w.Header().Set("ETag", etagOf(b, p))
	writeJSON(w, http.StatusOK, p)
}

func (b *Blog) writeErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, post.ErrInvalid):
		writeError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, ErrNotFound):
		writeError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, ErrExists), errors.Is(err, ErrConflict), errors.Is(err, post.ErrFormat):
		writeError(w, http.StatusConflict, err.Error())
	case errors.Is(err, ErrPrecondition):
		writeError(w, http.StatusPreconditionFailed, err.Error())
	case errors.Is(err, auth.ErrUnauthorized):
		writeError(w, http.StatusUnauthorized, err.Error())
	default:
		b.log.Printf("error: %v", err)
		msg := "internal error"
		if strings.Contains(err.Error(), "hugo build failed") {
			// the client needs Hugo's message to fix its post
			msg = err.Error()
		}
		writeError(w, http.StatusInternalServerError, msg)
	}
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
}
