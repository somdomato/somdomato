package settings

import (
	"context"
	"encoding/json"
	"slices"
)

// KeyOrnaments guarda, como JSON, o que está ligado em /admin/pagina-inicial.
const KeyOrnaments = "ornaments_config"

// Ornaments é a configuração dos adereços do logo. Guarda os desligados (e
// não os ligados) para que uma data nova já nasça ligada.
type Ornaments struct {
	Enabled  bool     `json:"enabled"`
	Disabled []string `json:"disabled"`
}

// DefaultOrnaments é a configuração usada enquanto o admin não salvar outra.
func DefaultOrnaments() Ornaments {
	return Ornaments{Enabled: true}
}

// Allows diz se o adereço pode aparecer.
func (o Ornaments) Allows(id string) bool {
	return o.Enabled && !slices.Contains(o.Disabled, id)
}

// GetOrnaments lê a configuração; ausente ou inválida cai no padrão.
func (s *Store) GetOrnaments(ctx context.Context) (Ornaments, error) {
	v, ok, err := s.get(ctx, KeyOrnaments)
	if err != nil || !ok {
		return DefaultOrnaments(), err
	}
	cfg := DefaultOrnaments()
	if json.Unmarshal([]byte(v), &cfg) != nil {
		return DefaultOrnaments(), nil
	}
	return cfg, nil
}

func (s *Store) SetOrnaments(ctx context.Context, o Ornaments) error {
	b, err := json.Marshal(o)
	if err != nil {
		return err
	}
	return s.set(ctx, KeyOrnaments, string(b))
}
