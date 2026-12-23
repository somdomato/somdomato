package httpserver

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/somdomato/somdomato/api/internal/uploads"
)

const (
	// maxSongUpload limita o corpo do envio — casa com client_max_body_size
	// do Nginx (ver 03-somdomato.com.conf.j2).
	maxSongUpload = 50 << 20 // 50MB

	// songUploadTimeout cobre a espera pela vez e a conversão; menor que o
	// proxy_read_timeout do Nginx para essa rota.
	songUploadTimeout = 5 * time.Minute
)

// Mensagens exibidas após o redirect (?erro= com códigos fixos, nunca texto
// livre vindo da URL).
var uploadFileErrors = map[string]string{
	"arquivo":   "O arquivo não é um MP3 ou OGG válido.",
	"tamanho":   "Arquivo grande demais (máx. 50MB).",
	"vazio":     "Selecione um arquivo de áudio.",
	"duracao":   "A música passa de 10 minutos.",
	"dados":     "Não foi possível identificar título e artista. Preencha os campos e envie de novo.",
	"duplicada": "Essa música já está na rádio ou na fila de envios.",
	"ffmpeg":    "Conversão indisponível: instale o ffmpeg no servidor.",
	"tempo":     "A conversão demorou demais. Tente de novo.",
	"interno":   "Não foi possível salvar. Tente de novo.",
}

func uploadFileNotice(r *http.Request) string {
	if r.URL.Query().Get("ok") == "1" {
		return "Música enviada e convertida. Ela já está na lista como pendente."
	}
	return ""
}

// parseSongUpload lê o formulário antes do requireCSRF: nele, um corpo acima
// do limite viraria "token CSRF inválido" em vez do erro de tamanho.
func parseSongUpload(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseMultipartForm(8 << 20); err != nil {
			code := "arquivo"
			var tooBig *http.MaxBytesError
			if errors.As(err, &tooBig) {
				code = "tamanho"
			}
			http.Redirect(w, r, "/admin/envios?erro="+code, http.StatusSeeOther)
			return
		}
		defer r.MultipartForm.RemoveAll()
		next(w, r)
	}
}

func handleAdminUploadFile(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		code := saveUploadedFile(app, r)
		target := "/admin/envios?ok=1"
		if code != "" {
			target = "/admin/envios?erro=" + code
		}
		http.Redirect(w, r, target, http.StatusSeeOther)
	}
}

// saveUploadedFile devolve o código do erro em uploadFileErrors, ou "".
func saveUploadedFile(app *App, r *http.Request) string {
	if app.Transcoder == nil {
		return "ffmpeg"
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		return "vazio"
	}
	defer file.Close()

	ctx, cancel := context.WithTimeout(r.Context(), songUploadTimeout)
	defer cancel()
	err = app.Uploads.CreateFromFile(ctx, app.Transcoder, app.Cfg.UploadsDir, uploads.FileInput{
		Filename: header.Filename, Title: r.FormValue("title"), Artist: r.FormValue("artist"),
		Genre:       r.FormValue("genre"),
		RequestedIP: clientIP(r), Src: file,
	})
	switch {
	case err == nil:
		return ""
	case errors.Is(err, uploads.ErrNotAudio):
		app.Log.Warn("arquivo recusado em /admin/envios", "error", err)
		return "arquivo"
	case errors.Is(err, uploads.ErrTooLong):
		return "duracao"
	case errors.Is(err, uploads.ErrMissingMeta):
		return "dados"
	case errors.Is(err, uploads.ErrDuplicate):
		return "duplicada"
	case errors.Is(err, context.DeadlineExceeded):
		return "tempo"
	}
	app.Log.Error("salvando arquivo enviado em /admin/envios", "error", err)
	return "interno"
}
