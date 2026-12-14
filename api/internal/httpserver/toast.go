package httpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"unicode/utf16"

	"github.com/somdomato/somdomato/api/internal/settings"
)

// Avisos (toasts) ao pedir ou enviar uma música. O servidor decide O QUE
// avisar (toastPayload, via HX-Trigger "sdmToast" ou embutido nos fragmentos
// de progresso do download) e a configuração do admin (/admin/avisos) diz
// COMO mostrar — static/js/toast.js lê as duas coisas.

// Eventos que geram aviso; cada um pode ser desligado no painel.
const (
	toastEventRequest  = "request"
	toastEventSend     = "send"
	toastEventSendDone = "sendDone"
)

// toastPayload é o aviso em si. As tags JSON são lidas por static/js/toast.js.
type toastPayload struct {
	Kind    string `json:"kind"` // success | error | info
	Event   string `json:"event"`
	Title   string `json:"title"`
	Message string `json:"message,omitempty"`
	Cover   string `json:"cover,omitempty"`
	// JobID: no aviso de envio aceito, o navegador acompanha o download
	// (/enviar/progresso/<id>) para avisar quando ele terminar, mesmo que o
	// modal já tenha sido fechado ou a pessoa tenha mudado de página.
	JobID string `json:"jobId,omitempty"`
	// ID evita repetir o mesmo aviso (ex.: replay do histórico do SSE).
	ID string `json:"id,omitempty"`
}

// toastConfig devolve a configuração dos avisos, em cache na memória — é
// lida em toda página (ver templates.SetToastConfigSource) e em todo
// pedido/envio, e só muda quando o admin salva o painel.
func (app *App) toastConfig(ctx context.Context) settings.Toast {
	if cfg := app.toastCfg.Load(); cfg != nil {
		return *cfg
	}
	cfg := settings.DefaultToast()
	if app.Settings != nil {
		c, err := app.Settings.GetToast(ctx)
		if err != nil {
			app.Log.Warn("lendo configuração dos avisos", "error", err)
			return cfg // não cacheia: tenta o banco de novo na próxima
		}
		cfg = c
	}
	app.toastCfg.Store(&cfg)
	return cfg
}

// toastConfigJSON é a configuração no formato lido por static/js/toast.js.
func (app *App) toastConfigJSON() string {
	b, err := json.Marshal(app.toastConfig(context.Background()))
	if err != nil {
		return "{}"
	}
	return string(b)
}

// toastWanted diz se o admin quer avisos para o evento.
func toastWanted(cfg settings.Toast, event string) bool {
	if !cfg.Enabled {
		return false
	}
	switch event {
	case toastEventRequest:
		return cfg.OnRequest
	case toastEventSend:
		return cfg.OnSend
	case toastEventSendDone:
		return cfg.OnSendDone
	}
	return false
}

// respondToast agenda o aviso na resposta (HX-Trigger "sdmToast") e, se
// closeModal, pede também o fechamento do modal de Pedidos/Enviar
// ("sdmModalDone", ver static/js/footer-modals.js). Com os avisos desligados
// para o evento, nada é enviado — nem o fechamento do modal, para que a
// mensagem continue visível dentro dele.
func respondToast(w http.ResponseWriter, r *http.Request, app *App, t toastPayload, closeModal bool) {
	if !toastWanted(app.toastConfig(r.Context()), t.Event) {
		return
	}
	triggers := map[string]any{"sdmToast": t}
	if closeModal {
		triggers["sdmModalDone"] = map[string]any{}
	}
	setHXTriggers(w, triggers)
}

// setHXTriggers grava o header HX-Trigger. O JSON é escapado para ASCII
// (\uXXXX) porque o XHR lê os headers como Latin-1 e acentos chegariam
// corrompidos.
func setHXTriggers(w http.ResponseWriter, triggers map[string]any) {
	b, err := json.Marshal(triggers)
	if err != nil {
		return
	}
	w.Header().Set("HX-Trigger", asciiJSON(string(b)))
}

func asciiJSON(s string) string {
	var sb strings.Builder
	for _, r := range s {
		switch {
		case r < 0x80:
			sb.WriteRune(r)
		case r <= 0xFFFF:
			fmt.Fprintf(&sb, `\u%04x`, r)
		default:
			r1, r2 := utf16.EncodeRune(r)
			fmt.Fprintf(&sb, `\u%04x\u%04x`, r1, r2)
		}
	}
	return sb.String()
}

// toastAttr serializa um aviso para o atributo data-sdm-toast dos
// fragmentos de progresso do download (ver components.EnviarDone).
func toastAttr(t toastPayload) string {
	b, err := json.Marshal(t)
	if err != nil {
		return ""
	}
	return string(b)
}
