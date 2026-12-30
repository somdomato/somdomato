// Serve o arquivo de áudio por ID do banco (nunca por path cru do
// cliente) e as capas resolvidas em runtime — porta de
// api/music/file/[id]/route.ts.
package httpserver

import (
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/somdomato/somdomato/api/config"
	"github.com/somdomato/somdomato/api/internal/audiofile"
	"github.com/somdomato/somdomato/api/internal/banners"
	"github.com/somdomato/somdomato/api/internal/cover"
)

func registerFileRoutes(mux *http.ServeMux, app *App) {
	mux.HandleFunc("GET /music/file/{id}", handleMusicFile(app))
	mux.Handle("GET /covers/", handleCovers(app))
	mux.HandleFunc("GET /banners/{file}", handleBannerFile(app))
}

// handleBannerFile serve as imagens do slider da home. O nome é aleatório e
// nunca reaproveitado (ver banners.SaveUpload), então o cache pode ser
// "imutável" — trocar uma imagem sempre gera uma URL nova.
func handleBannerFile(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("file")
		if !banners.ValidFilename(name) {
			http.NotFound(w, r)
			return
		}
		path := filepath.Join(banners.Dir(app.Cfg.CoversDir), name)
		if !fileExistsOnDisk(path) {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		http.ServeFile(w, r, path)
	}
}

// handleCovers serve as capas em disco, mas nunca deixa uma <img> quebrada:
// se o arquivo referenciado não existir (removido, volume recriado, colisão
// de slug entre artistas...), redireciona para a capa padrão do site em vez
// de responder 404. O redirect é temporário e sem cache pra que a capa
// verdadeira volte a aparecer assim que o arquivo existir de novo.
func handleCovers(app *App) http.Handler {
	dir := coversDir(app.Cfg)
	files := http.StripPrefix("/covers/", http.FileServer(http.Dir(dir)))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rel := path.Clean("/" + strings.TrimPrefix(r.URL.Path, "/covers/"))
		info, err := os.Stat(filepath.Join(dir, filepath.FromSlash(rel)))
		// Uma capa nunca executa nada, mesmo um SVG aberto direto na barra de
		// endereços.
		w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox")
		if err == nil && info.IsDir() {
			http.NotFound(w, r) // o FileServer listaria os arquivos
			return
		}
		if err != nil {
			w.Header().Set("Cache-Control", "no-store")
			http.Redirect(w, r, currentArtistCover(r, app, rel), http.StatusTemporaryRedirect)
			return
		}
		// Capas de artista têm nome = hash do conteúdo (ver
		// artistcover.SaveCover): a URL nunca é reaproveitada para outra
		// imagem, então pode ficar em cache para sempre.
		if strings.HasPrefix(rel, "/artistas/") && !strings.HasSuffix(rel, "/cover.webp") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			files.ServeHTTP(w, r)
			return
		}
		// A URL de uma capa é fixa (ex.: artistas/<slug>/cover.webp) e é
		// sobrescrita quando o admin envia outra: sem isto o navegador
		// reaproveita a antiga por cache heurístico. no-cache obriga a
		// revalidar (If-Modified-Since → 304 barato quando nada mudou).
		w.Header().Set("Cache-Control", "no-cache")
		files.ServeHTTP(w, r)
	})
}

// currentArtistCover resolve para onde mandar uma URL de capa que não existe
// mais em disco. Uma capa de artista antiga (trocada pelo admin, mas ainda
// presa no "tocando agora" ou numa página aberta antes da troca) vai para a
// capa atual do mesmo artista — assim player, blocos e páginas convergem para
// a mesma imagem; o resto vai para a capa padrão do site.
func currentArtistCover(r *http.Request, app *App, rel string) string {
	dir, _, ok := strings.Cut(strings.TrimPrefix(rel, "/artistas/"), "/")
	if app.ArtistCovers == nil || !strings.HasPrefix(rel, "/artistas/") || !ok || dir == "" {
		return cover.DefaultCover
	}
	current, err := app.ArtistCovers.CurrentInDir(r.Context(), dir)
	if err != nil || current == "" || current == "/covers"+rel {
		return cover.DefaultCover
	}
	return current
}

func coversDir(cfg *config.Config) string {
	return cfg.CoversDir
}

func handleMusicFile(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil {
			http.Error(w, "id inválido", http.StatusBadRequest)
			return
		}

		song, err := app.Songs.GetByID(r.Context(), id)
		if err != nil {
			app.Log.Error("buscando música para stream", "error", err)
			http.Error(w, "erro interno", http.StatusInternalServerError)
			return
		}
		if song == nil {
			http.Error(w, "música não encontrada", http.StatusNotFound)
			return
		}
		if !fileExistsOnDisk(song.Path) {
			http.Error(w, "arquivo não encontrado em disco", http.StatusNotFound)
			return
		}

		// Content-Type pelo formato real (audio/mpeg ou audio/ogg) — o
		// catálogo mistura MP3 e OGG (ver internal/audiofile).
		w.Header().Set("Content-Type", audiofile.ContentType(song.Path))
		// http.ServeFile já implementa suporte a Range/If-Range para seek
		// de áudio — não há motivo para reimplementar isso à mão.
		http.ServeFile(w, r, song.Path)
	}
}
