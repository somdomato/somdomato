package components

import (
	"strconv"
	"strings"
)

func itoa(n int64) string {
	return strconv.FormatInt(n, 10)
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
