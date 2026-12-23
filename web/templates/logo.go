package templates

import (
	"strconv"
	"time"

	"github.com/somdomato/somdomato/web"
)

// LogoOrnament é o adereço de data comemorativa sobreposto ao logo.
type LogoOrnament struct {
	ID string // vazio: nenhum adereço no ar
	// CheckAt é quando static/js/adereco.js deve perguntar de novo ao
	// servidor (GET /adereco) qual adereço mostrar.
	CheckAt time.Time
}

// Src é a URL do SVG, ou "" sem adereço.
func (o LogoOrnament) Src() string {
	if o.ID == "" {
		return ""
	}
	return "/static/images/aderecos/" + o.ID + ".svg?v=" + web.AssetVersion()
}

func (o LogoOrnament) checkAtMillis() string {
	if o.CheckAt.IsZero() {
		return ""
	}
	return strconv.FormatInt(o.CheckAt.UnixMilli(), 10)
}

// logoOrnament é registrada pelo servidor (ver httpserver.NewRouter), no
// mesmo esquema de toastConfig.
var logoOrnament func() LogoOrnament

// SetLogoOrnamentSource registra a fonte do adereço no ar.
func SetLogoOrnamentSource(fn func() LogoOrnament) {
	logoOrnament = fn
}

func currentOrnament() LogoOrnament {
	if logoOrnament == nil {
		return LogoOrnament{}
	}
	return logoOrnament()
}
