package templates

import "github.com/somdomato/somdomato/web/templates/components"

// totalClicks fornece o total de cliques (pageviews) mostrado no rodapé.
// O rodapé é renderizado por todas as páginas, via vários Layouts; em vez
// de passar o número por cada handler, o servidor registra a fonte uma vez
// (ver httpserver.NewRouter). Devolve ok=false enquanto a contagem inicial
// não terminou — o rodapé omite o número nesse meio tempo.
var totalClicks func() (n int64, ok bool)

// SetTotalClicksSource registra a fonte do total de cliques do rodapé.
func SetTotalClicksSource(fn func() (int64, bool)) {
	totalClicks = fn
}

// footerClicks devolve o total formatado ("" se indisponível).
func footerClicks() string {
	if totalClicks == nil {
		return ""
	}
	n, ok := totalClicks()
	if !ok {
		return ""
	}
	return components.FormatThousands(n)
}
