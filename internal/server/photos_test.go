package server

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/pedrOfsilveira/sc25kgo/internal/store"
)

func pngBytes(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{uint8(x), uint8(y), 200, 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func do(t *testing.T, srv *httptest.Server, method, path string, body []byte) *http.Response {
	t.Helper()
	req, err := http.NewRequest(method, srv.URL+path, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	res, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { res.Body.Close() })
	return res
}

func TestRunPhotoLifecycle(t *testing.T) {
	srv := newTestServer(t, "")
	var created struct {
		Run store.RunRecord `json:"run"`
	}
	if code := call(t, srv, "POST", "/api/runs", `{"stageId":1,"status":"completed"}`, &created); code != 201 {
		t.Fatalf("create run = %d", code)
	}

	// Upload a PNG larger than the stored size: it must come back as a
	// downscaled JPEG.
	res := do(t, srv, "PUT", "/api/runs/1/photo", pngBytes(t, 2000, 1000))
	if res.StatusCode != 200 {
		body, _ := io.ReadAll(res.Body)
		t.Fatalf("upload = %d %s", res.StatusCode, body)
	}

	var runs []store.RunRecord
	call(t, srv, "GET", "/api/runs", "", &runs)
	if len(runs) != 1 || !strings.HasPrefix(runs[0].PhotoURL, "/api/runs/1/photo?v=") {
		t.Fatalf("photoUrl = %q", runs[0].PhotoURL)
	}

	res = do(t, srv, "GET", runs[0].PhotoURL, nil)
	if res.StatusCode != 200 || res.Header.Get("Content-Type") != "image/jpeg" {
		t.Fatalf("get photo = %d %s", res.StatusCode, res.Header.Get("Content-Type"))
	}
	img, err := jpeg.Decode(res.Body)
	if err != nil {
		t.Fatalf("stored photo is not a JPEG: %v", err)
	}
	if b := img.Bounds(); b.Dx() != maxPhotoSide || b.Dy() != maxPhotoSide/2 {
		t.Errorf("stored size = %dx%d, want %dx%d", b.Dx(), b.Dy(), maxPhotoSide, maxPhotoSide/2)
	}

	if res := do(t, srv, "DELETE", "/api/runs/1/photo", nil); res.StatusCode != 204 {
		t.Fatalf("delete = %d", res.StatusCode)
	}
	if res := do(t, srv, "GET", "/api/runs/1/photo", nil); res.StatusCode != 404 {
		t.Errorf("get after delete = %d, want 404", res.StatusCode)
	}
}

func TestRunPhotoErrors(t *testing.T) {
	srv := newTestServer(t, "")
	call(t, srv, "POST", "/api/runs", `{"stageId":1,"status":"completed"}`, nil)

	cases := []struct {
		name, method, path string
		body               []byte
		want               int
	}{
		{"not an image", "PUT", "/api/runs/1/photo", []byte("hello"), 400},
		{"unknown run", "PUT", "/api/runs/99/photo", pngBytes(t, 10, 10), 404},
		{"bad id", "PUT", "/api/runs/x/photo", pngBytes(t, 10, 10), 400},
		{"no photo yet", "GET", "/api/runs/1/photo", nil, 404},
		{"too large", "PUT", "/api/runs/1/photo", make([]byte, maxPhotoBytes+1), 413},
	}
	for _, c := range cases {
		if res := do(t, srv, c.method, c.path, c.body); res.StatusCode != c.want {
			t.Errorf("%s: status = %d, want %d", c.name, res.StatusCode, c.want)
		}
	}
}

func TestDownscaleKeepsSmallImages(t *testing.T) {
	small := image.NewRGBA(image.Rect(0, 0, 100, 50))
	if got := downscale(small, 1600); got != image.Image(small) {
		t.Error("small image should be returned unchanged")
	}
	tall := downscale(image.NewRGBA(image.Rect(0, 0, 800, 3200)), 1600)
	if b := tall.Bounds(); b.Dx() != 400 || b.Dy() != 1600 {
		t.Errorf("tall image scaled to %dx%d, want 400x1600", b.Dx(), b.Dy())
	}
}
