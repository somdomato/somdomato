package components

import (
	"strconv"
	"strings"
)

func itoa(n int64) string {
	return strconv.FormatInt(n, 10)
}

// formatWeight exibe um peso com no máximo uma casa decimal, sem ".0"
// sobrando (4 → "4", 3.05 → "3,1"), no formato decimal brasileiro.
func formatWeight(w float64) string {
	s := strconv.FormatFloat(w, 'f', 1, 64)
	s = strings.TrimSuffix(s, ".0")
	return strings.Replace(s, ".", ",", 1)
}

// FormatThousands formata um inteiro com separador de milhar brasileiro
// (1234567 → "1.234.567"). Espelhado em static/js/listeners.js.
func FormatThousands(n int64) string {
	s := strconv.FormatInt(n, 10)
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	var b strings.Builder
	for i, c := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte('.')
		}
		b.WriteRune(c)
	}
	if neg {
		return "-" + b.String()
	}
	return b.String()
}
