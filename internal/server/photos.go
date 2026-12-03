package server

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	_ "image/png" // accept PNG uploads too
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

// Photo evidence for runs.
//
// The browser resizes photos before upload, but the server never trusts that:
// every upload is decoded and re-encoded as JPEG. That validates the file,
// caps its size and strips metadata such as EXIF GPS coordinates.
const (
	maxPhotoBytes = 8 << 20 // raw upload limit
	maxPhotoPixel = 6000    // reject absurd dimensions before decoding
	maxPhotoSide  = 1600    // stored photos are scaled down to this
	photoQuality  = 82
)

func runID(w http.ResponseWriter, r *http.Request) (int, bool) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil || id <= 0 {
		respondError(w, http.StatusBadRequest, "invalid run id")
		return 0, false
	}
	return id, true
}

func (s *Server) photoPath(file string) string {
	return filepath.Join(s.opts.PhotoDir, filepath.Base(file))
}

// handlePutPhoto stores (or replaces) the photo of a run. The body is the raw
// image (JPEG or PNG), not multipart.
func (s *Server) handlePutPhoto(w http.ResponseWriter, r *http.Request) {
	id, ok := runID(w, r)
	if !ok {
		return
	}
	userID := currentUser(r).ID
	old, err := s.store.RunPhoto(r.Context(), userID, id)
	if err != nil {
		s.fail(w, r, err)
		return
	}

	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxPhotoBytes))
	if err != nil {
		respondError(w, http.StatusRequestEntityTooLarge, "photo must be smaller than 8 MB")
		return
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		respondError(w, http.StatusBadRequest, "photo must be a JPEG or PNG image")
		return
	}
	if cfg.Width > maxPhotoPixel || cfg.Height > maxPhotoPixel {
		respondError(w, http.StatusBadRequest, "photo dimensions are too large")
		return
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		respondError(w, http.StatusBadRequest, "photo could not be decoded")
		return
	}
	img = downscale(img, maxPhotoSide)

	before := s.badgesOrNil(r, userID)
	file := fmt.Sprintf("run-%d-%d.jpg", id, time.Now().UnixNano())
	if err := writeJPEG(s.photoPath(file), img); err != nil {
		s.fail(w, r, err)
		return
	}
	url, err := s.store.SetRunPhoto(r.Context(), userID, id, file)
	if err != nil {
		os.Remove(s.photoPath(file))
		s.fail(w, r, err)
		return
	}
	if old != "" {
		os.Remove(s.photoPath(old))
	}
	respondJSON(w, http.StatusOK, map[string]any{"photoUrl": url, "newBadges": s.newBadges(r, userID, before)})
}

func (s *Server) handleGetPhoto(w http.ResponseWriter, r *http.Request) {
	id, ok := runID(w, r)
	if !ok {
		return
	}
	file, err := s.store.RunPhoto(r.Context(), currentUser(r).ID, id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if file == "" {
		respondError(w, http.StatusNotFound, "run has no photo")
		return
	}
	f, err := os.Open(s.photoPath(file))
	if errors.Is(err, os.ErrNotExist) {
		respondError(w, http.StatusNotFound, "photo file is missing")
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	defer f.Close()
	// The URL carries ?v=<file>, so a given URL never changes content.
	w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	w.Header().Set("Content-Type", "image/jpeg")
	http.ServeContent(w, r, file, time.Time{}, f)
}

func (s *Server) handleDeletePhoto(w http.ResponseWriter, r *http.Request) {
	id, ok := runID(w, r)
	if !ok {
		return
	}
	userID := currentUser(r).ID
	old, err := s.store.RunPhoto(r.Context(), userID, id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if _, err := s.store.SetRunPhoto(r.Context(), userID, id, ""); err != nil {
		s.fail(w, r, err)
		return
	}
	if old != "" {
		os.Remove(s.photoPath(old))
	}
	w.WriteHeader(http.StatusNoContent)
}

// removePhotos deletes photo files of a removed runner (best effort).
func (s *Server) removePhotos(files []string) {
	for _, f := range files {
		if err := os.Remove(s.photoPath(f)); err != nil && !errors.Is(err, os.ErrNotExist) {
			s.log.Warn("remove photo", "file", f, "err", err)
		}
	}
}

// writeJPEG encodes img to a temp file and renames it into place, so a crash
// never leaves a half-written photo behind.
func writeJPEG(path string, img image.Image) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("create photo dir: %w", err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".upload-*")
	if err != nil {
		return fmt.Errorf("create temp photo: %w", err)
	}
	defer os.Remove(tmp.Name()) // no-op after a successful rename
	if err := jpeg.Encode(tmp, img, &jpeg.Options{Quality: photoQuality}); err != nil {
		tmp.Close()
		return fmt.Errorf("encode photo: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("write photo: %w", err)
	}
	return os.Rename(tmp.Name(), path)
}

// downscale shrinks img so its longest side is at most max pixels, using a
// simple box filter (averages the source pixels behind each target pixel).
// Images that are already small enough are returned unchanged.
func downscale(src image.Image, maxSide int) image.Image {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= maxSide && h <= maxSide {
		return src
	}
	scale := float64(maxSide) / float64(w)
	if h > w {
		scale = float64(maxSide) / float64(h)
	}
	dw, dh := int(float64(w)*scale), int(float64(h)*scale)
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))

	for y := 0; y < dh; y++ {
		sy0 := b.Min.Y + y*h/dh
		sy1 := max(b.Min.Y+(y+1)*h/dh, sy0+1)
		for x := 0; x < dw; x++ {
			sx0 := b.Min.X + x*w/dw
			sx1 := max(b.Min.X+(x+1)*w/dw, sx0+1)
			var r, g, bl, a, n uint64
			for sy := sy0; sy < sy1; sy++ {
				for sx := sx0; sx < sx1; sx++ {
					cr, cg, cb, ca := src.At(sx, sy).RGBA()
					r, g, bl, a = r+uint64(cr), g+uint64(cg), bl+uint64(cb), a+uint64(ca)
					n++
				}
			}
			i := dst.PixOffset(x, y)
			dst.Pix[i+0] = uint8(r / n >> 8)
			dst.Pix[i+1] = uint8(g / n >> 8)
			dst.Pix[i+2] = uint8(bl / n >> 8)
			dst.Pix[i+3] = uint8(a / n >> 8)
		}
	}
	return dst
}
