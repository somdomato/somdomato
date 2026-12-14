package httpserver

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/somdomato/somdomato/api/config"
)

func TestHandleOGCover(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "artistas", "clayton-e-romario")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	src := image.NewRGBA(image.Rect(0, 0, 1600, 900))
	for y := 0; y < 900; y++ {
		for x := 0; x < 1600; x++ {
			src.Set(x, y, color.RGBA{uint8(x), uint8(y), 80, 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, src); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "cover.png"), buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	h := handleOGCover(&App{Cfg: &config.Config{CoversDir: dir}, Log: slog.New(slog.NewTextHandler(io.Discard, nil))})

	// Com o sufixo .jpg (URL atual) e sem ele (URLs antigas em cache).
	for _, p := range []string{"/og/covers/artistas/clayton-e-romario/cover.png.jpg", "/og/covers/artistas/clayton-e-romario/cover.png"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, p, nil))
		if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/jpeg" {
			t.Fatalf("%s: status %d content-type %q", p, rec.Code, rec.Header().Get("Content-Type"))
		}
		img, err := jpeg.Decode(rec.Body)
		if err != nil {
			t.Fatal(err)
		}
		if b := img.Bounds(); b.Dx() != ogImageSize || b.Dy() != ogImageSize {
			t.Fatalf("tamanho %v, quero %dx%d", b, ogImageSize, ogImageSize)
		}
	}
	var rec *httptest.ResponseRecorder

	for _, p := range []string{"/og/covers/sumiu.jpg", "/og/covers/../../etc/passwd"} {
		rec = httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, p, nil))
		if rec.Code != http.StatusTemporaryRedirect {
			t.Fatalf("%s: status %d", p, rec.Code)
		}
	}
}
