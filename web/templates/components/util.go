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
