// Package ornaments é o calendário dos adereços do logo: em cada data
// comemorativa um enfeite animado (static/images/aderecos/<ID>.svg) é
// sobreposto à árvore do logotipo. Só cuida das datas; o que está ligado
// fica em settings.Ornaments e a exibição em templates/logo.templ.
package ornaments

import "time"

// LeadDays é quantos dias antes da data o adereço começa a aparecer.
const LeadDays = 7

// Brasilia é o fuso que decide quando o adereço entra e sai (GMT-3, sem
// horário de verão), independente do fuso do servidor e do visitante.
var Brasilia = time.FixedZone("GMT-3", -3*60*60)

// Ornament é uma data comemorativa e seu adereço.
type Ornament struct {
	// ID é gravado nas configurações e dá nome ao SVG: não renomeie.
	ID   string
	Name string
	Hint string
	date func(year int) time.Time
}

// All lista os adereços na ordem do calendário.
var All = []Ornament{
	{"ano-novo", "Ano-novo", "Chapéu de festa e fogos.", fixed(time.January, 1)},
	{"carnaval", "Carnaval", "Máscara com plumas e confete.", easterOffset(-47)},
	{"dia-da-mulher", "Dia da Mulher", "Copa florida, com pétalas caindo.", fixed(time.March, 8)},
	{"pascoa", "Páscoa", "Coelho saindo da copa e ovos.", easterOffset(0)},
	{"dia-do-sertanejo", "Dia do Sertanejo", "Chapéu de peão e notas musicais.", fixed(time.May, 3)},
	{"dia-das-maes", "Dia das Mães", "Ninho com a mãe e os filhotes.", nthSunday(time.May, 2)},
	{"dia-dos-namorados", "Dia dos Namorados", "Corações pendurados nos galhos.", fixed(time.June, 12)},
	{"sao-joao", "São João", "Bandeirinhas e fogueira.", fixed(time.June, 24)},
	{"dia-dos-pais", "Dia dos Pais", "Óculos, bigode e gravata.", nthSunday(time.August, 2)},
	{"independencia", "Dia da Independência", "Bandeira do Brasil tremulando na copa.", fixed(time.September, 7)},
	{"dia-das-criancas", "Dia das Crianças", "Cata-vento e balões.", fixed(time.October, 12)},
	{"halloween", "Halloween", "Abóbora acesa e morcegos.", fixed(time.October, 31)},
	{"natal", "Natal", "Estrela, pisca-pisca e neve.", fixed(time.December, 25)},
}

// Occurrence é uma ocorrência do adereço num ano: visível em [Start, End).
type Occurrence struct {
	Ornament
	Date  time.Time // meia-noite do dia comemorado
	Start time.Time // LeadDays antes, à meia-noite
	End   time.Time // meia-noite que encerra o dia comemorado
}

// Contains diz se t está na janela de exibição.
func (o Occurrence) Contains(t time.Time) bool {
	return !t.Before(o.Start) && t.Before(o.End)
}

// Next devolve a ocorrência em andamento ou, se não houver, a próxima.
func (o Ornament) Next(now time.Time) Occurrence {
	for year := now.In(Brasilia).Year(); ; year++ {
		d := o.date(year)
		occ := Occurrence{Ornament: o, Date: d, Start: d.AddDate(0, 0, -LeadDays), End: d.AddDate(0, 0, 1)}
		if now.Before(occ.End) {
			return occ
		}
	}
}

// Current devolve o adereço a exibir em now entre os aceitos por enabled.
// Quando duas janelas se cruzam (Natal e Ano-novo), vale a data mais próxima.
func Current(now time.Time, enabled func(id string) bool) (cur Occurrence, ok bool) {
	for _, o := range All {
		if !enabled(o.ID) {
			continue
		}
		if occ := o.Next(now); occ.Contains(now) && (!ok || occ.Date.Before(cur.Date)) {
			cur, ok = occ, true
		}
	}
	return cur, ok
}

// NextChange é o próximo instante em que o resultado de Current pode mudar.
func NextChange(now time.Time) time.Time {
	var next time.Time
	for _, o := range All {
		occ := o.Next(now)
		t := occ.Start
		if occ.Contains(now) {
			t = occ.End
		}
		if next.IsZero() || t.Before(next) {
			next = t
		}
	}
	return next
}

func day(year int, month time.Month, d int) time.Time {
	return time.Date(year, month, d, 0, 0, 0, 0, Brasilia)
}

func fixed(month time.Month, d int) func(int) time.Time {
	return func(year int) time.Time { return day(year, month, d) }
}

// nthSunday é o n-ésimo domingo do mês.
func nthSunday(month time.Month, n int) func(int) time.Time {
	return func(year int) time.Time {
		first := day(year, month, 1)
		return first.AddDate(0, 0, (7-int(first.Weekday()))%7+7*(n-1))
	}
}

func easterOffset(days int) func(int) time.Time {
	return func(year int) time.Time { return easter(year).AddDate(0, 0, days) }
}

// easter calcula o domingo de Páscoa (algoritmo gregoriano anônimo).
func easter(y int) time.Time {
	a, b, c := y%19, y/100, y%100
	d, e := b/4, b%4
	g := (8*b + 13) / 25
	h := (19*a + b - d - g + 15) % 30
	i, k := c/4, c%4
	l := (32 + 2*e + 2*i - h - k) % 7
	m := (a + 11*h + 22*l) / 451
	n := h + l - 7*m + 114
	return day(y, time.Month(n/31), n%31+1)
}
