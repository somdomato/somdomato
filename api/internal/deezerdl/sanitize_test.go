package deezerdl

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestSanitize(t *testing.T) {
	for in, want := range map[string]string{
		"Teodoro & Sampaio":         "Teodoro e Sampaio",
		"Simone&Simaria":            "Simone e Simaria",
		"Doidão por você (Ao vivo)": "Doidão por você (Ao vivo)",
		"Voce\u0302":                "Você", // NFD -> NFC
		"AC/DC":                     "AC-DC",
		"../../etc/passwd":          "-..-etc-passwd",
		"Dona: \"Maria\" #1?\x00\n": "Dona Maria 1",
		"Pingo d’Água":              "Pingo d'Água",
		"...Baby One More Time":     "Baby One More Time",
		"  espaços   demais  ":      "espaços demais",
	} {
		if got := sanitize(in); got != want {
			t.Errorf("sanitize(%q) = %q, esperado %q", in, got, want)
		}
	}

	long := sanitize("a" + strings.Repeat("ã", 300))
	if len(long) > maxNamePart || !utf8.ValidString(long) {
		t.Errorf("nome longo mal cortado: %d bytes, %q", len(long), long)
	}
}
