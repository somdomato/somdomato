package admin

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/a-h/templ"
	"github.com/somdomato/somdomato/api/config"
	"github.com/somdomato/somdomato/api/models"
)

var genreColors = map[config.Genre]string{
	config.GenreGeral:     "#34d399",
	config.GenreGaucha:    "#38bdf8",
	config.GenreModao:     "#fbbf24",
	config.GenreArrocha:   "#fb7185",
	config.GenreRomantico: "#a78bfa",
}

const (
	colorVisitors = "#34d399"
	colorClicks   = "#38bdf8"
)

var (
	monthAbbrev = [...]string{"jan", "fev", "mar", "abr", "mai", "jun", "jul", "ago", "set", "out", "nov", "dez"}
	monthNames  = [...]string{"janeiro", "fevereiro", "março", "abril", "maio", "junho", "julho", "agosto", "setembro", "outubro", "novembro", "dezembro"}
	// Indexado por time.Weekday (0 = domingo).
	weekdayAbbrev = [...]string{"dom", "seg", "ter", "qua", "qui", "sex", "sáb"}
	weekdayNames  = [...]string{"domingo", "segunda", "terça", "quarta", "quinta", "sexta", "sábado"}
)

// --- Formatação pt-BR --------------------------------------------------------

// fmtInt: 1234567 → "1.234.567".
func fmtInt(n int64) string {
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

// fmtDec: 1234.56 com 1 casa → "1.234,6".
func fmtDec(v float64, decimals int) string {
	s := strconv.FormatFloat(math.Abs(v), 'f', decimals, 64)
	intPart, frac, _ := strings.Cut(s, ".")
	n, _ := strconv.ParseInt(intPart, 10, 64)
	out := fmtInt(n)
	if frac != "" {
		out += "," + frac
	}
	if v < 0 && strings.Trim(s, "0.") != "" {
		out = "-" + out
	}
	return out
}

func fmtShortDate(t time.Time) string { return t.In(models.StatsLocation).Format("02/01") }
func fmtDate(t time.Time) string      { return t.In(models.StatsLocation).Format("02/01/2006") }

func fmtDayLong(t time.Time) string {
	t = t.In(models.StatsLocation)
	return weekdayAbbrev[t.Weekday()] + ", " + t.Format("02/01/2006")
}

func fmtMonthLong(t time.Time) string {
	t = t.In(models.StatsLocation)
	return monthNames[t.Month()-1] + " de " + strconv.Itoa(t.Year())
}

// rangeLabel descreve uma janela [from, to) de forma legível.
func rangeLabel(from, to time.Time) string {
	from, to = from.In(models.StatsLocation), to.In(models.StatsLocation)
	last := to.Add(-time.Second)
	if to.Sub(from) <= 26*time.Hour && from.Day() == last.Day() {
		return fmtDayLong(from) + ", " + from.Format("15:04") + "–" + to.Format("15:04")
	}
	if to.Sub(from) <= 26*time.Hour {
		return fmtShortDate(from) + " " + from.Format("15:04") + " – " + fmtShortDate(to) + " " + to.Format("15:04")
	}
	return fmtDate(from) + " – " + fmtDate(last)
}

// --- Variações ---------------------------------------------------------------

type delta struct {
	Show  bool    // há base de comparação
	New   bool    // anterior era zero e atual não
	Pct   float64 // variação percentual
	Prev  string  // valor anterior já formatado (tooltip)
	Worse bool    // queda
}

func makeDelta(cur, prev float64, prevFmt string, has bool) delta {
	if !has {
		return delta{}
	}
	d := delta{Show: true, Prev: prevFmt}
	switch {
	case prev == 0 && cur == 0:
		d.Pct = 0
	case prev == 0:
		d.New = true
	default:
		d.Pct = (cur - prev) / prev * 100
	}
	d.Worse = d.Pct < 0
	return d
}

func (d delta) Text() string {
	switch {
	case d.New:
		return "novo"
	case math.Abs(d.Pct) < 0.05:
		return "= 0%"
	case d.Pct > 0:
		return "▲ " + fmtDec(d.Pct, 1) + "%"
	default:
		return "▼ " + fmtDec(-d.Pct, 1) + "%"
	}
}

func (d delta) Class() string {
	switch {
	case d.New || d.Pct >= 0.05:
		return "bg-emerald-500/10 text-emerald-300 ring-emerald-500/20"
	case d.Pct <= -0.05:
		return "bg-red-500/10 text-red-300 ring-red-500/20"
	default:
		return "bg-white/5 text-neutral-400 ring-white/10"
	}
}

// --- Rótulos dos buckets -----------------------------------------------------

// bucketLabels devolve o rótulo curto (eixo X) e o completo (tooltip) de
// cada bucket, conforme a granularidade.
func bucketLabels(buckets []time.Time, unit models.Granularity) (axis, tips []string) {
	axis = make([]string, len(buckets))
	tips = make([]string, len(buckets))
	multiDay := len(buckets) > 0 && buckets[len(buckets)-1].Sub(buckets[0]) >= 24*time.Hour
	for i, t := range buckets {
		t = t.In(models.StatsLocation)
		switch unit {
		case models.GranHour:
			axis[i] = t.Format("15h")
			if multiDay {
				axis[i] = fmtShortDate(t) + " " + t.Format("15h")
			}
			tips[i] = fmtDayLong(t) + " · " + t.Format("15h") + "–" + t.Add(time.Hour).Format("15h")
		case models.GranDay:
			axis[i] = fmtShortDate(t)
			tips[i] = fmtDayLong(t)
		case models.GranWeek:
			axis[i] = fmtShortDate(t)
			tips[i] = "Semana de " + fmtDate(t) + " a " + fmtShortDate(t.AddDate(0, 0, 6))
		default:
			axis[i] = monthAbbrev[t.Month()-1] + "/" + t.Format("06")
			tips[i] = fmtMonthLong(t)
		}
	}
	return axis, tips
}

func visitBuckets(points []models.VisitPoint) []time.Time {
	out := make([]time.Time, len(points))
	for i, p := range points {
		out[i] = p.Bucket
	}
	return out
}

// visitChart monta o gráfico de visitantes x cliques, com o período
// anterior tracejado quando a comparação está ligada.
func visitChart(d StatsData) templ.Component {
	buckets := visitBuckets(d.VisitSeries)
	axis, tips := bucketLabels(buckets, d.Range.Unit)
	visits := make([]float64, len(d.VisitSeries))
	clicks := make([]float64, len(d.VisitSeries))
	for i, p := range d.VisitSeries {
		visits[i] = float64(p.Visits)
		clicks[i] = float64(p.Clicks)
	}
	series := []chartSeries{
		{Label: "Visitantes", Color: colorVisitors, Values: visits},
		{Label: "Cliques", Color: colorClicks, Values: clicks},
	}
	if d.ShowCompare() && len(d.PrevVisitSeries) > 0 {
		_, prevTips := bucketLabels(visitBuckets(d.PrevVisitSeries), d.Range.Unit)
		pv := make([]float64, len(d.PrevVisitSeries))
		pc := make([]float64, len(d.PrevVisitSeries))
		for i, p := range d.PrevVisitSeries {
			pv[i] = float64(p.Visits)
			pc[i] = float64(p.Clicks)
		}
		series = append(series,
			chartSeries{Label: "Visitantes (anterior)", Color: colorVisitors, Values: pv, Dashed: true, Tips: prevTips},
			chartSeries{Label: "Cliques (anterior)", Color: colorClicks, Values: pc, Dashed: true, Tips: prevTips},
		)
	}
	return lineChart(series, axis, tips)
}

// alignListeners distribui as médias de ouvintes de cada rádio nos buckets
// do gráfico (rádio sem amostra num bucket fica com 0, ex.: servidor fora
// do ar).
func alignListeners(points []models.ListenerPoint, buckets []time.Time) map[config.Genre][]float64 {
	idx := make(map[int64]int, len(buckets))
	for i, b := range buckets {
		idx[b.Unix()] = i
	}
	out := map[config.Genre][]float64{}
	for _, p := range points {
		i, ok := idx[p.Bucket.Unix()]
		if !ok {
			continue
		}
		g := config.Genre(p.Genre)
		if out[g] == nil {
			out[g] = make([]float64, len(buckets))
		}
		out[g][i] = math.Round(p.Listeners*10) / 10
	}
	return out
}

// listenerChart monta o gráfico de ouvintes médios por rádio. Com uma rádio
// filtrada, mostra só ela (e o período anterior tracejado).
func listenerChart(d StatsData) templ.Component {
	buckets := visitBuckets(d.VisitSeries)
	axis, tips := bucketLabels(buckets, d.Range.Unit)
	byGenre := alignListeners(d.ListenSeries, buckets)

	var series []chartSeries
	for _, g := range config.AllGenres {
		if d.Filter.Radio != "" && string(g) != d.Filter.Radio {
			continue
		}
		values, ok := byGenre[g]
		if !ok {
			if d.Filter.Radio == "" {
				continue
			}
			values = make([]float64, len(buckets))
		}
		series = append(series, chartSeries{Label: g.Label(), Color: genreColors[g], Values: values, Decimals: 1})
	}
	if d.Filter.Radio != "" && d.ShowCompare() && len(d.PrevVisitSeries) > 0 {
		prevBuckets := visitBuckets(d.PrevVisitSeries)
		_, prevTips := bucketLabels(prevBuckets, d.Range.Unit)
		g := config.Genre(d.Filter.Radio)
		values := alignListeners(d.PrevListenSeries, prevBuckets)[g]
		if values == nil {
			values = make([]float64, len(prevBuckets))
		}
		series = append(series, chartSeries{Label: g.Label() + " (anterior)", Color: genreColors[g], Values: values, Dashed: true, Tips: prevTips, Decimals: 1})
	}
	if len(series) == 0 {
		return emptyChart()
	}
	return lineChart(series, axis, tips)
}

// --- Mapa de calor -----------------------------------------------------------

type heatRow struct {
	Label string
	Cells []heatCellView
}

type heatCellView struct {
	Count int64
	Style string
	Tip   string
}

// heatRows monta a grade segunda→domingo × 0h→23h com intensidade relativa
// ao maior valor.
func heatRows(cells []models.HeatCell) []heatRow {
	var grid [8][24]int64
	var max int64
	for _, c := range cells {
		if c.Weekday < 1 || c.Weekday > 7 || c.Hour < 0 || c.Hour > 23 {
			continue
		}
		grid[c.Weekday][c.Hour] = c.Count
		if c.Count > max {
			max = c.Count
		}
	}
	rows := make([]heatRow, 0, 7)
	for dow := 1; dow <= 7; dow++ {
		wd := dow % 7 // ISODOW 7 = domingo = time.Weekday 0
		row := heatRow{Label: weekdayAbbrev[wd]}
		for h := 0; h < 24; h++ {
			n := grid[dow][h]
			alpha := 0.04
			if max > 0 && n > 0 {
				alpha = 0.12 + 0.88*math.Sqrt(float64(n)/float64(max))
			}
			noun := "visitantes"
			if n == 1 {
				noun = "visitante"
			}
			row.Cells = append(row.Cells, heatCellView{
				Count: n,
				Style: fmt.Sprintf("background-color: rgb(52 211 153 / %.2f)", alpha),
				Tip:   fmt.Sprintf("%s, %02dh–%02dh: %s %s", capitalize(weekdayNames[wd]), h, (h+1)%24, fmtInt(n), noun),
			})
		}
		rows = append(rows, row)
	}
	return rows
}

func capitalize(s string) string {
	if s == "" {
		return s
	}
	r := []rune(s)
	return strings.ToUpper(string(r[0])) + string(r[1:])
}

// --- Destaques automáticos ---------------------------------------------------

// insights gera frases curtas a partir dos dados já carregados — sem
// consultas extras.
func insights(d StatsData) []string {
	var out []string

	var best models.HeatCell
	for _, c := range d.Heatmap {
		if c.Count > best.Count {
			best = c
		}
	}
	if best.Count > 0 {
		out = append(out, fmt.Sprintf("Horário de pico: %s às %dh (%s visitantes no total).",
			weekdayNames[best.Weekday%7], best.Hour, fmtInt(best.Count)))
	}

	if len(d.TopDays) > 0 {
		td := d.TopDays[0]
		out = append(out, fmt.Sprintf("Dia mais movimentado: %s, com %s visitantes e %s cliques.",
			fmtDayLong(td.Day), fmtInt(td.Visitors), fmtInt(td.Pageviews)))
	}

	if d.Totals.Visitors > 0 {
		pct := float64(d.Totals.NewVisitors) / float64(d.Totals.Visitors) * 100
		out = append(out, fmt.Sprintf("%s%% dos visitantes vieram pela primeira vez; %s voltaram.",
			fmtDec(pct, 0), fmtInt(d.Totals.ReturningVisitors())))
	}

	var topGenre config.Genre
	topAvg := 0.0
	for _, g := range config.AllGenres {
		if s, ok := d.GenreStats[string(g)]; ok && s.Avg > topAvg {
			topGenre, topAvg = g, s.Avg
		}
	}
	if topAvg > 0 {
		out = append(out, fmt.Sprintf("Rádio mais ouvida: %s, com média de %s ouvintes simultâneos.",
			topGenre.Label(), fmtDec(topAvg, 1)))
	}

	if d.Range.Period == models.PeriodThisMonth && d.Totals.Pageviews > 0 {
		now := d.Range.To
		monthStart := d.Range.From
		monthEnd := monthStart.AddDate(0, 1, 0)
		elapsed := now.Sub(monthStart).Hours()
		if elapsed >= 24 {
			factor := monthEnd.Sub(monthStart).Hours() / elapsed
			out = append(out, fmt.Sprintf("Projeção para %s: ~%s cliques e ~%s horas ouvidas, no ritmo atual.",
				monthNames[monthStart.Month()-1], fmtInt(int64(float64(d.Totals.Pageviews)*factor)), fmtInt(int64(d.Totals.ListenerHours*factor))))
		}
	}

	if d.Range.HasPrev() && d.PrevTotals.Visitors > 0 {
		dv := makeDelta(float64(d.Totals.Visitors), float64(d.PrevTotals.Visitors), "", true)
		dir := "acima"
		if dv.Worse {
			dir = "abaixo"
		}
		out = append(out, fmt.Sprintf("Visitantes %s%% %s do período anterior (%s).",
			fmtDec(math.Abs(dv.Pct), 1), dir, rangeLabel(d.Range.PrevFrom, d.Range.PrevTo)))
	}
	return out
}
