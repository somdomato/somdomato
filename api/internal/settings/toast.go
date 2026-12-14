package settings

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
)

// KeyToast guarda, como um único JSON, a configuração dos avisos (toasts)
// mostrados ao pedir ou enviar uma música — ver /admin/avisos e
// static/js/toast.js.
const KeyToast = "toast_config"

// Posições aceitas para os avisos (desktop) e no celular.
var (
	ToastPositions       = []string{"top-left", "top-center", "top-right", "bottom-left", "bottom-center", "bottom-right"}
	ToastMobilePositions = []string{"top", "bottom"}
	ToastStyles          = []string{"glass", "solid", "accent"}
)

// Limites dos campos numéricos.
const (
	MinToastSeconds = 2
	MaxToastSeconds = 30
	MinToastVisible = 1
	MaxToastVisible = 5
)

// Toast é a configuração dos avisos. As tags JSON são o formato lido pelo
// navegador (static/js/toast.js) — mantenha os dois em sincronia.
type Toast struct {
	Enabled        bool   `json:"enabled"`
	Position       string `json:"position"`
	MobilePosition string `json:"mobilePosition"`
	Style          string `json:"style"`
	// Duração (segundos) dos avisos de sucesso/informação e dos de erro —
	// erro costuma pedir mais tempo de leitura.
	DurationSeconds      int  `json:"duration"`
	ErrorDurationSeconds int  `json:"errorDuration"`
	MaxVisible           int  `json:"maxVisible"`
	ShowProgress         bool `json:"showProgress"`
	PauseOnHover         bool `json:"pauseOnHover"`
	ShowClose            bool `json:"showClose"`
	ShowCover            bool `json:"showCover"`
	// Quais eventos geram aviso.
	OnRequest  bool `json:"onRequest"`  // pedido de música
	OnSend     bool `json:"onSend"`     // envio aceito (download começou)
	OnSendDone bool `json:"onSendDone"` // download terminou (ou falhou)
}

// DefaultToast é a configuração usada enquanto o admin não salvar outra.
func DefaultToast() Toast {
	return Toast{
		Enabled: true, Position: "bottom-right", MobilePosition: "bottom", Style: "glass",
		DurationSeconds: 5, ErrorDurationSeconds: 8, MaxVisible: 3,
		ShowProgress: true, PauseOnHover: true, ShowClose: true, ShowCover: true,
		OnRequest: true, OnSend: true, OnSendDone: true,
	}
}

// Validate confere enums e limites.
func (t Toast) Validate() error {
	switch {
	case !slices.Contains(ToastPositions, t.Position):
		return fmt.Errorf("posição inválida: %q", t.Position)
	case !slices.Contains(ToastMobilePositions, t.MobilePosition):
		return fmt.Errorf("posição no celular inválida: %q", t.MobilePosition)
	case !slices.Contains(ToastStyles, t.Style):
		return fmt.Errorf("estilo inválido: %q", t.Style)
	case t.DurationSeconds < MinToastSeconds || t.DurationSeconds > MaxToastSeconds,
		t.ErrorDurationSeconds < MinToastSeconds || t.ErrorDurationSeconds > MaxToastSeconds:
		return fmt.Errorf("duração deve estar entre %d e %d segundos", MinToastSeconds, MaxToastSeconds)
	case t.MaxVisible < MinToastVisible || t.MaxVisible > MaxToastVisible:
		return fmt.Errorf("avisos simultâneos devem estar entre %d e %d", MinToastVisible, MaxToastVisible)
	}
	return nil
}

// GetToast lê a configuração; ausente ou inválida cai no padrão.
func (s *Store) GetToast(ctx context.Context) (Toast, error) {
	out := DefaultToast()
	v, ok, err := s.get(ctx, KeyToast)
	if err != nil || !ok {
		return out, err
	}
	// Decodifica por cima do padrão: campos novos, ausentes num JSON salvo
	// por uma versão anterior, ficam com o valor padrão.
	cfg := DefaultToast()
	if json.Unmarshal([]byte(v), &cfg) != nil || cfg.Validate() != nil {
		return out, nil
	}
	return cfg, nil
}

func (s *Store) SetToast(ctx context.Context, t Toast) error {
	if err := t.Validate(); err != nil {
		return err
	}
	b, err := json.Marshal(t)
	if err != nil {
		return err
	}
	return s.set(ctx, KeyToast, string(b))
}
