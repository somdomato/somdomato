package ornaments

import (
	"io/fs"
	"testing"
	"time"

	"github.com/somdomato/somdomato/web"
)

func all(string) bool { return true }

func at(s string) time.Time {
	t, err := time.ParseInLocation("2006-01-02 15:04:05", s, Brasilia)
	if err != nil {
		panic(err)
	}
	return t
}

func TestMovableDates(t *testing.T) {
	cases := []struct{ id, now, want string }{
		{"pascoa", "2024-01-01 00:00:00", "2024-03-31"},
		{"pascoa", "2025-01-01 00:00:00", "2025-04-20"},
		{"pascoa", "2027-01-01 00:00:00", "2027-03-28"},
		{"pascoa", "2038-01-01 00:00:00", "2038-04-25"},
		{"carnaval", "2025-01-01 00:00:00", "2025-03-04"},
		{"carnaval", "2027-01-01 00:00:00", "2027-02-09"},
		{"dia-das-maes", "2025-01-01 00:00:00", "2025-05-11"},
		{"dia-das-maes", "2022-01-01 00:00:00", "2022-05-08"}, // mês começa no domingo
		{"dia-dos-pais", "2027-01-01 00:00:00", "2027-08-08"}, // idem
		{"ano-novo", "2026-12-26 00:00:00", "2027-01-01"},
	}
	for _, c := range cases {
		for _, o := range All {
			if o.ID != c.id {
				continue
			}
			if got := o.Next(at(c.now)).Date.Format("2006-01-02"); got != c.want {
				t.Errorf("%s a partir de %s = %s, quero %s", c.id, c.now, got, c.want)
			}
		}
	}
}

func TestCurrentWindow(t *testing.T) {
	cases := []struct{ now, want string }{
		{"2026-12-17 23:59:59", ""},
		{"2026-12-18 00:00:00", "natal"},
		{"2026-12-25 23:59:59", "natal"}, // a janela do Ano-novo já abriu; vale o Natal
		{"2026-12-26 00:00:00", "ano-novo"},
		{"2027-01-01 23:59:59", "ano-novo"},
		{"2027-01-02 00:00:00", ""},
		{"2027-06-04 23:59:59", ""},
		{"2027-06-05 00:00:00", "dia-dos-namorados"},
		{"2027-06-13 00:00:00", ""},
		{"2027-08-30 23:59:59", ""},
		{"2027-08-31 00:00:00", "independencia"},
		{"2027-09-07 23:59:59", "independencia"},
		{"2027-09-08 00:00:00", ""},
	}
	for _, c := range cases {
		// O fuso de quem pergunta não pode influenciar.
		cur, _ := Current(at(c.now).UTC(), all)
		if cur.ID != c.want {
			t.Errorf("%s: %q, quero %q", c.now, cur.ID, c.want)
		}
	}
}

func TestCurrentSkipsDisabled(t *testing.T) {
	cur, ok := Current(at("2026-12-25 12:00:00"), func(id string) bool { return id != "natal" })
	if !ok || cur.ID != "ano-novo" {
		t.Errorf("com o Natal desligado: %q", cur.ID)
	}
	if _, ok := Current(at("2026-12-25 12:00:00"), func(string) bool { return false }); ok {
		t.Error("nada deveria aparecer com tudo desligado")
	}
}

func TestNextChange(t *testing.T) {
	cases := map[string]string{
		"2026-12-10 08:00:00": "2026-12-18 00:00:00",
		"2026-12-25 23:59:59": "2026-12-26 00:00:00",
		"2026-12-26 00:00:00": "2027-01-02 00:00:00",
	}
	for now, want := range cases {
		if got := NextChange(at(now)); !got.Equal(at(want)) {
			t.Errorf("NextChange(%s) = %s, quero %s", now, got, want)
		}
	}
}

func TestEveryOrnamentHasImage(t *testing.T) {
	for _, o := range All {
		if _, err := fs.Stat(web.StaticFS(), "images/aderecos/"+o.ID+".svg"); err != nil {
			t.Errorf("%s: %v", o.ID, err)
		}
	}
}
