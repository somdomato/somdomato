package httpserver

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/somdomato/somdomato/api/config"
	"github.com/somdomato/somdomato/api/internal/cover"
)

func TestHandleCoversFallsBackToDefault(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "artistas", "panda"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "artistas", "panda", "cover.webp"), []byte("img"), 0o644); err != nil {
		t.Fatal(err)
	}
	h := handleCovers(&App{Cfg: &config.Config{CoversDir: dir}})

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/covers/artistas/panda/cover.webp", nil))
	if rec.Code != http.StatusOK || rec.Body.String() != "img" {
		t.Fatalf("arquivo existente: status %d body %q", rec.Code, rec.Body.String())
	}

	if got := rec.Header().Get("Cache-Control"); got != "no-cache" {
		t.Fatalf("capa legada (nome fixo) deve revalidar: Cache-Control %q", got)
	}

	// Capa com nome = hash do conteúdo (artistcover.SaveCover): imutável.
	if err := os.WriteFile(filepath.Join(dir, "artistas", "panda", "0123456789abcdef.webp"), []byte("img2"), 0o644); err != nil {
		t.Fatal(err)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/covers/artistas/panda/0123456789abcdef.webp", nil))
	if rec.Code != http.StatusOK || rec.Body.String() != "img2" {
		t.Fatalf("capa com hash: status %d body %q", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Cache-Control"); got != "public, max-age=31536000, immutable" {
		t.Fatalf("capa com hash deve ser imutável: Cache-Control %q", got)
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/covers/artistas/sumiu/cover.webp", nil))
	if rec.Code != http.StatusTemporaryRedirect || rec.Header().Get("Location") != cover.DefaultCover {
		t.Fatalf("arquivo ausente: status %d location %q", rec.Code, rec.Header().Get("Location"))
	}

	for _, dir := range []string{"/covers/", "/covers/artistas/", "/covers/artistas/panda/"} {
		rec = httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, dir, nil))
		if rec.Code != http.StatusNotFound {
			t.Errorf("%s lista o diretório: status %d", dir, rec.Code)
		}
	}
}
