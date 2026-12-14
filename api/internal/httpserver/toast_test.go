package httpserver

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/somdomato/somdomato/api/internal/settings"
)

func appWithToast(cfg settings.Toast) *App {
	app := &App{}
	app.toastCfg.Store(&cfg)
	return app
}

func TestRespondToastSetsTriggers(t *testing.T) {
	app := appWithToast(settings.DefaultToast())
	rec := httptest.NewRecorder()
	respondToast(rec, httptest.NewRequest(http.MethodPost, "/pedidos/solicitar", nil), app,
		toastPayload{Kind: "success", Event: toastEventRequest, Title: "Pedido adicionado à fila!", Message: "Evidências"}, true)

	header := rec.Header().Get("HX-Trigger")
	for _, r := range header {
		if r > 0x7f {
			t.Fatalf("HX-Trigger deve ser ASCII (XHR lê headers como Latin-1): %q", header)
		}
	}
	var got map[string]json.RawMessage
	if err := json.Unmarshal([]byte(header), &got); err != nil {
		t.Fatalf("HX-Trigger inválido: %v", err)
	}
	if _, ok := got["sdmModalDone"]; !ok {
		t.Fatal("esperava sdmModalDone")
	}
	var toast toastPayload
	if err := json.Unmarshal(got["sdmToast"], &toast); err != nil || toast.Title != "Pedido adicionado à fila!" {
		t.Fatalf("sdmToast inesperado: %s (%v)", got["sdmToast"], err)
	}
}

func TestRespondToastRespectsConfig(t *testing.T) {
	cases := map[string]func(*settings.Toast){
		"desligado":        func(c *settings.Toast) { c.Enabled = false },
		"pedido desligado": func(c *settings.Toast) { c.OnRequest = false },
	}
	for name, mutate := range cases {
		cfg := settings.DefaultToast()
		mutate(&cfg)
		rec := httptest.NewRecorder()
		respondToast(rec, httptest.NewRequest(http.MethodPost, "/", nil), appWithToast(cfg),
			toastPayload{Kind: "success", Event: toastEventRequest, Title: "x"}, true)
		// Sem aviso, o modal também não fecha: a mensagem fica visível nele.
		if h := rec.Header().Get("HX-Trigger"); h != "" {
			t.Errorf("%s: não esperava HX-Trigger, veio %q", name, h)
		}
	}

	cfg := settings.DefaultToast()
	cfg.OnRequest = false
	rec := httptest.NewRecorder()
	respondToast(rec, httptest.NewRequest(http.MethodPost, "/", nil), appWithToast(cfg),
		toastPayload{Kind: "info", Event: toastEventSend, Title: "x"}, false)
	if h := rec.Header().Get("HX-Trigger"); !strings.Contains(h, "sdmToast") || strings.Contains(h, "sdmModalDone") {
		t.Errorf("envio com pedido desligado: HX-Trigger %q", h)
	}
}
