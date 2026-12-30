package httpserver

import (
	"bytes"
	"image"
	_ "image/gif" // decoders registrados para image.Decode
	"image/jpeg"
	_ "image/png"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

// Prévia de link (OpenGraph) das capas: o WhatsApp não mostra og:image em
// WebP (formato das capas de artista e das enviadas pelo admin) nem imagens
// muito pesadas (as capas embutidas nos MP3 chegam a vários MB). Por isso
// og:image aponta para /og/covers/<caminho da capa>, que devolve a mesma
// capa recortada em quadrado, 600x600, em JPEG leve.
const (
	ogImageSize    = 600
	ogImageQuality = 85
	ogCacheMax     = 256
	// ogImageExt é acrescentado ao caminho da capa em og:image
	// (/og/covers/x.webp.jpg) para a extensão bater com o JPEG devolvido.
	ogImageExt = ".jpg"
)

type ogCacheEntry struct {
	modTime time.Time
	size    int64
	data    []byte
}

var (
	ogCacheMu sync.Mutex
	ogCache   = map[string]ogCacheEntry{}
)

func registerOGImageRoutes(mux *http.ServeMux, app *App) {
	mux.HandleFunc("GET /og/covers/", handleOGCover(app))
}

func handleOGCover(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		rel := path.Clean("/" + strings.TrimPrefix(r.URL.Path, "/og/covers/"))
		if rel == "/" {
			http.NotFound(w, r)
			return
		}
		file, info, err := ogCoverFile(coversDir(app.Cfg), rel)
		if err != nil {
			http.Redirect(w, r, "/static/images/som-do-mato-og.jpg", http.StatusTemporaryRedirect)
			return
		}

		data, err := ogCoverJPEG(file, info)
		if err != nil {
			app.Log.Warn("gerando imagem de prévia", "path", rel, "error", err)
			http.Redirect(w, r, "/static/images/som-do-mato-og.jpg", http.StatusTemporaryRedirect)
			return
		}

		w.Header().Set("Content-Type", "image/jpeg")
		w.Header().Set("Content-Length", strconv.Itoa(len(data)))
		w.Header().Set("Cache-Control", "public, max-age=86400")
		w.Header().Set("Last-Modified", info.ModTime().UTC().Format(http.TimeFormat))
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if r.Method != http.MethodHead {
			_, _ = w.Write(data)
		}
	}
}

// ogCoverFile acha a capa de origem: primeiro sem o sufixo ogImageExt
// (/og/covers/x.webp.jpg -> x.webp), depois o caminho inteiro (URLs antigas,
// sem sufixo, que crawlers ainda guardam).
func ogCoverFile(dir, rel string) (string, os.FileInfo, error) {
	candidates := []string{rel}
	if base, ok := strings.CutSuffix(rel, ogImageExt); ok && path.Ext(base) != "" {
		candidates = []string{base, rel}
	}
	var lastErr error = os.ErrNotExist
	for _, c := range candidates {
		file := filepath.Join(dir, filepath.FromSlash(c))
		info, err := os.Stat(file)
		if err == nil && !info.IsDir() {
			return file, info, nil
		}
		if err != nil {
			lastErr = err
		}
	}
	return "", nil, lastErr
}

// ogCoverJPEG converte (com cache em memória, invalidado quando o arquivo
// muda) a capa em file para o JPEG da prévia.
func ogCoverJPEG(file string, info os.FileInfo) ([]byte, error) {
	ogCacheMu.Lock()
	if e, ok := ogCache[file]; ok && e.modTime.Equal(info.ModTime()) && e.size == info.Size() {
		ogCacheMu.Unlock()
		return e.data, nil
	}
	ogCacheMu.Unlock()

	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	src, _, err := image.Decode(f)
	if err != nil {
		return nil, err
	}

	// Recorte central quadrado, redimensionado para ogImageSize.
	b := src.Bounds()
	side := min(b.Dx(), b.Dy())
	crop := image.Rect(0, 0, side, side).Add(image.Pt(b.Min.X+(b.Dx()-side)/2, b.Min.Y+(b.Dy()-side)/2))
	out := min(side, ogImageSize)
	dst := image.NewRGBA(image.Rect(0, 0, out, out))
	draw.CatmullRom.Scale(dst, dst.Bounds(), src, crop, draw.Src, nil)

	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, dst, &jpeg.Options{Quality: ogImageQuality}); err != nil {
		return nil, err
	}
	data := buf.Bytes()

	ogCacheMu.Lock()
	if len(ogCache) >= ogCacheMax {
		for k := range ogCache { // descarta uma entrada qualquer
			delete(ogCache, k)
			break
		}
	}
	ogCache[file] = ogCacheEntry{modTime: info.ModTime(), size: info.Size(), data: data}
	ogCacheMu.Unlock()
	return data, nil
}
