package blog

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"

	"github.com/CyrilGendarme/go-blog/store"
)

var imageTypes = map[string]string{
	"image/png":  ".png",
	"image/jpeg": ".jpg",
	"image/gif":  ".gif",
	"image/webp": ".webp",
	"image/avif": ".avif",
}

const maxPixels = 50_000_000

// SaveImage stores an uploaded image as static/<UploadsDir>/<hash>.<ext> (the
// name comes from the content: no client-chosen file names, and the same
// image twice is one file). It is also copied to the publishDir so it is
// served before the next build. Returns its site path.
func (b *Blog) SaveImage(data []byte) (string, error) {
	if len(data) == 0 || int64(len(data)) > b.cfg.MaxImageBytes {
		return "", fmt.Errorf("%w: image must be 1 byte to %d MB", ErrInvalid, b.cfg.MaxImageBytes>>20)
	}
	ct := http.DetectContentType(data)
	if isAVIF(data) {
		ct = "image/avif"
	}
	ext, ok := imageTypes[ct]
	if !ok {
		return "", fmt.Errorf("%w: only PNG, JPEG, GIF, WebP and AVIF images (got %s)", ErrInvalid, ct)
	}
	if ct == "image/png" || ct == "image/jpeg" || ct == "image/gif" {
		cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
		if err != nil {
			return "", fmt.Errorf("%w: the image cannot be read: %v", ErrInvalid, err)
		}
		if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width*cfg.Height > maxPixels {
			return "", fmt.Errorf("%w: image dimensions out of range", ErrInvalid)
		}
	}
	sum := sha256.Sum256(data)
	name := hex.EncodeToString(sum[:16]) + ext
	rel := filepath.FromSlash(b.cfg.UploadsDir)
	src := filepath.Join(b.Store.Root, "static", rel, name)
	if !b.Store.Within(src) {
		return "", errors.New("invalid uploads dir")
	}
	if _, err := os.Stat(src); err != nil {
		if err := store.WriteAtomic(src, data); err != nil {
			return "", err
		}
	}
	pub := filepath.Join(b.cfg.PublicDir, rel, name)
	if _, err := os.Stat(pub); err != nil {
		if err := store.WriteAtomic(pub, data); err != nil {
			b.log.Printf("copy image to publishDir: %v", err)
		}
	}
	return "/" + b.cfg.UploadsDir + "/" + name, nil
}

func isAVIF(b []byte) bool {
	return len(b) >= 12 && string(b[4:8]) == "ftyp" && (string(b[8:12]) == "avif" || string(b[8:12]) == "avis")
}

func (b *Blog) handleImage(w http.ResponseWriter, r *http.Request, body []byte) {
	mt, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	var data []byte
	switch {
	case err == nil && mt == "multipart/form-data":
		mr := multipart.NewReader(bytes.NewReader(body), params["boundary"])
		for {
			part, err := mr.NextPart()
			if err == io.EOF {
				break
			}
			if err != nil {
				writeError(w, http.StatusBadRequest, "invalid multipart body")
				return
			}
			if part.FormName() == "file" {
				data, err = io.ReadAll(io.LimitReader(part, b.cfg.MaxImageBytes+1))
				if err != nil {
					writeError(w, http.StatusBadRequest, "invalid multipart body")
					return
				}
				break
			}
		}
		if data == nil {
			writeError(w, http.StatusBadRequest, `multipart field "file" is missing`)
			return
		}
	case err == nil && (mt == "application/octet-stream" || imageTypes[mt] != ""):
		data = body
	default:
		writeError(w, http.StatusUnsupportedMediaType, "send multipart/form-data (field \"file\") or the raw image")
		return
	}
	u, err := b.SaveImage(data)
	if err != nil {
		b.writeErr(w, err)
		return
	}
	b.log.Printf("%s uploaded %s", Client(r.Context()), u)
	writeJSON(w, http.StatusCreated, map[string]string{"url": u})
}
