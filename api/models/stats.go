package models

import (
	"time"
	_ "time/tzdata" // garante America/Sao_Paulo mesmo em imagens sem zoneinfo
)

// StatsTimeZone é o fuso usado para agrupar (Postgres, via AT TIME ZONE) e
// exibir as estatísticas — "hoje", "este mês" e os buckets dos gráficos
// seguem o horário de Brasília, independente do fuso do servidor.
const StatsTimeZone = "America/Sao_Paulo"

var StatsLocation = func() *time.Location {
	loc, err := time.LoadLocation(StatsTimeZone)
	if err != nil {
		return time.Local
	}
	return loc
}()

// WallClock reinterpreta um timestamp "sem fuso" vindo do Postgres (que o
// pgx entrega como UTC) como horário de parede em StatsLocation.
func WallClock(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), t.Second(), 0, StatsLocation)
}

// Period é a janela de tempo usada para filtrar o painel de estatísticas
// (ver internal/analytics e web/templates/pages/admin/stats.templ).
type Period string

const (
	PeriodToday     Period = "hoje"
	Period24h       Period = "24h"
	Period7d        Period = "7d"
	Period30d       Period = "30d"
	PeriodThisMonth Period = "mes"
	PeriodLastMonth Period = "mes-anterior"
	PeriodThisYear  Period = "ano"
	Period12m       Period = "12m"
	PeriodAll       Period = "tudo"
	PeriodCustom    Period = "personalizado"
)

// AllPeriods na ordem de exibição dos filtros.
var AllPeriods = []Period{
	PeriodToday, Period24h, Period7d, Period30d, PeriodThisMonth,
	PeriodLastMonth, PeriodThisYear, Period12m, PeriodAll, PeriodCustom,
}

var periodLabels = map[Period]string{
	PeriodToday:     "Hoje",
	Period24h:       "24 horas",
	Period7d:        "7 dias",
	Period30d:       "30 dias",
	PeriodThisMonth: "Este mês",
	PeriodLastMonth: "Mês passado",
	PeriodThisYear:  "Este ano",
	Period12m:       "12 meses",
	PeriodAll:       "Tudo",
	PeriodCustom:    "Personalizado",
}

// legacyPeriods mantém funcionando links/cookies antigos (?periodo=mensal).
var legacyPeriods = map[string]Period{
	"diario":  Period24h,
	"semanal": Period7d,
	"mensal":  Period30d,
	"anual":   Period12m,
}

func (p Period) Label() string {
	if l, ok := periodLabels[p]; ok {
		return l
	}
	return string(p)
}

// ParsePeriod valida um período vindo da query string.
func ParsePeriod(s string) (Period, bool) {
	if p, ok := legacyPeriods[s]; ok {
		return p, true
	}
	if _, ok := periodLabels[Period(s)]; ok {
		return Period(s), true
	}
	return "", false
}

// Granularity é o agrupamento dos gráficos (argumento de date_trunc).
type Granularity string

const (
	GranAuto  Granularity = "auto"
	GranHour  Granularity = "hour"
	GranDay   Granularity = "day"
	GranWeek  Granularity = "week"
	GranMonth Granularity = "month"
)

var AllGranularities = []Granularity{GranAuto, GranHour, GranDay, GranWeek, GranMonth}

var granLabels = map[Granularity]string{
	GranAuto:  "Automático",
	GranHour:  "Por hora",
	GranDay:   "Por dia",
	GranWeek:  "Por semana",
	GranMonth: "Por mês",
}

func (g Granularity) Label() string { return granLabels[g] }

func ParseGranularity(s string) (Granularity, bool) {
	_, ok := granLabels[Granularity(s)]
	return Granularity(s), ok
}

var granApprox = map[Granularity]time.Duration{
	GranHour:  time.Hour,
	GranDay:   24 * time.Hour,
	GranWeek:  7 * 24 * time.Hour,
	GranMonth: 30 * 24 * time.Hour,
}

// maxBuckets limita a quantidade de pontos de um gráfico — acima disso a
// granularidade escolhida é trocada pela automática (ex.: "por hora" em
// "tudo" geraria dezenas de milhares de pontos).
const maxBuckets = 800

// StatsRange é a janela resolvida de um filtro: intervalo atual
// [From, To), o intervalo anterior equivalente para comparação e a
// granularidade dos gráficos.
type StatsRange struct {
	Period   Period
	From     time.Time
	To       time.Time
	PrevFrom time.Time
	PrevTo   time.Time
	Unit     Granularity
}

// HasPrev indica se existe um período anterior para comparar ("tudo" não tem).
func (r StatsRange) HasPrev() bool { return !r.PrevFrom.IsZero() && r.PrevTo.After(r.PrevFrom) }

// ResolveRange calcula as janelas de um período. customFrom/customTo são
// datas (00:00, inclusive) usadas só em PeriodCustom; firstEvent é o
// primeiro registro existente, usado como início de "tudo".
func ResolveRange(p Period, customFrom, customTo time.Time, g Granularity, now, firstEvent time.Time) StatsRange {
	now = now.In(StatsLocation)
	today := startOfDay(now)
	monthStart := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, StatsLocation)
	r := StatsRange{Period: p, To: now}

	// shiftDays compara com a janela que começa n dias antes e tem a mesma
	// duração — "7 dias" até 19h40 de hoje contra os 7 dias anteriores até
	// 19h40, alinhados à meia-noite.
	shiftDays := func(n int) {
		r.PrevFrom = r.From.AddDate(0, 0, -n)
		r.PrevTo = minTime(r.PrevFrom.Add(r.To.Sub(r.From)), r.From)
	}

	switch p {
	case PeriodToday:
		r.From = today
		r.PrevFrom = today.AddDate(0, 0, -1)
		r.PrevTo = r.PrevFrom.Add(now.Sub(today))
	case Period24h:
		r.From = now.Add(-24 * time.Hour)
		r.PrevFrom, r.PrevTo = r.From.Add(-24*time.Hour), r.From
	case Period7d:
		r.From = today.AddDate(0, 0, -6)
		shiftDays(7)
	case Period30d:
		r.From = today.AddDate(0, 0, -29)
		shiftDays(30)
	case PeriodThisMonth:
		// Mês até agora x mesmo trecho do mês anterior (comparação justa:
		// dia 10 contra dia 10, não contra o mês anterior inteiro).
		r.From = monthStart
		r.PrevFrom = monthStart.AddDate(0, -1, 0)
		r.PrevTo = minTime(now.AddDate(0, -1, 0), monthStart)
	case PeriodLastMonth:
		r.From = monthStart.AddDate(0, -1, 0)
		r.To = monthStart
		r.PrevFrom = monthStart.AddDate(0, -2, 0)
		r.PrevTo = r.From
	case PeriodThisYear:
		r.From = time.Date(now.Year(), 1, 1, 0, 0, 0, 0, StatsLocation)
		r.PrevFrom = r.From.AddDate(-1, 0, 0)
		r.PrevTo = minTime(now.AddDate(-1, 0, 0), r.From)
	case Period12m:
		r.From = monthStart.AddDate(0, -11, 0)
		r.PrevFrom = r.From.AddDate(-1, 0, 0)
		r.PrevTo = minTime(now.AddDate(-1, 0, 0), r.From)
	case PeriodCustom:
		from, to := startOfDay(customFrom.In(StatsLocation)), startOfDay(customTo.In(StatsLocation))
		if customFrom.IsZero() {
			from = today.AddDate(0, 0, -6)
		}
		if customTo.IsZero() {
			to = today
		}
		if to.Before(from) {
			from, to = to, from
		}
		r.From = from
		r.To = minTime(to.AddDate(0, 0, 1), now)
		if !r.To.After(r.From) {
			r.To = r.From.Add(time.Hour)
		}
		shiftDays(int(to.Sub(from).Hours()/24+0.5) + 1)
	default: // PeriodAll
		r.Period = PeriodAll
		if firstEvent.IsZero() || firstEvent.After(now) {
			r.From = today
		} else {
			r.From = startOfDay(firstEvent.In(StatsLocation))
		}
	}

	r.Unit = autoUnit(r.To.Sub(r.From))
	if g != GranAuto && g != "" {
		if approx, ok := granApprox[g]; ok && r.To.Sub(r.From)/approx <= maxBuckets {
			r.Unit = g
		}
	}
	return r
}

func autoUnit(d time.Duration) Granularity {
	switch {
	case d <= 2*24*time.Hour:
		return GranHour
	case d <= 92*24*time.Hour:
		return GranDay
	case d <= 400*24*time.Hour:
		return GranWeek
	default:
		return GranMonth
	}
}

func startOfDay(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, t.Location())
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

// AnalyticsTotals alimenta os cards (KPIs) do painel de estatísticas.
type AnalyticsTotals struct {
	Visitors      int64     // visitantes únicos (visitor_id distintos)
	Pageviews     int64     // cliques/pageviews
	NewVisitors   int64     // visitantes cujo primeiro acesso caiu no período
	AvgListeners  float64   // média de ouvintes simultâneos (todas as rádios)
	PeakListeners int64     // pico de ouvintes simultâneos
	PeakAt        time.Time // quando ocorreu o pico
	ListenerHours float64   // horas ouvidas (soma das amostras por minuto / 60)
}

// Plataformas de instalação do app (PWA), enviadas por static/js/install.js.
const (
	PlatformAndroid = "android"
	PlatformIOS     = "ios"
	PlatformDesktop = "desktop"
)

func IsValidInstallPlatform(s string) bool {
	return s == PlatformAndroid || s == PlatformIOS || s == PlatformDesktop
}

// InstallCount conta instalações do app: no período, no anterior e desde
// sempre.
type InstallCount struct {
	Period int64
	Prev   int64
	Total  int64
}

// InstallStats são as instalações do app por plataforma.
type InstallStats map[string]InstallCount

// Sum soma todas as plataformas.
func (s InstallStats) Sum() InstallCount {
	var t InstallCount
	for _, c := range s {
		t.Period += c.Period
		t.Prev += c.Prev
		t.Total += c.Total
	}
	return t
}

// PagesPerVisitor é a média de páginas vistas por visitante.
func (t AnalyticsTotals) PagesPerVisitor() float64 {
	if t.Visitors == 0 {
		return 0
	}
	return float64(t.Pageviews) / float64(t.Visitors)
}

// ReturningVisitors são os visitantes do período que já tinham vindo antes.
func (t AnalyticsTotals) ReturningVisitors() int64 { return t.Visitors - t.NewVisitors }

// PageSort é a ordenação da tabela por página.
type PageSort string

const (
	SortClicks PageSort = "cliques"
	SortVisits PageSort = "visitas"
	SortOnline PageSort = "online"
	SortGrowth PageSort = "crescimento"
	SortPath   PageSort = "pagina"
)

var AllPageSorts = []PageSort{SortClicks, SortVisits, SortOnline, SortGrowth, SortPath}

var pageSortLabels = map[PageSort]string{
	SortClicks: "Mais cliques",
	SortVisits: "Mais visitantes",
	SortOnline: "Mais online agora",
	SortGrowth: "Maior crescimento",
	SortPath:   "Caminho (A–Z)",
}

func (s PageSort) Label() string { return pageSortLabels[s] }

func IsValidPageSort(s string) bool {
	_, ok := pageSortLabels[PageSort(s)]
	return ok
}

// PageStat é a linha da tabela "visitas e cliques por página".
type PageStat struct {
	Path       string
	Visits     int64
	Clicks     int64
	Online     int64
	PrevClicks int64
}

// VisitPoint é um ponto do gráfico de visitas/cliques ao longo do tempo.
type VisitPoint struct {
	Bucket time.Time
	Visits int64
	Clicks int64
}

// ListenerPoint é um ponto do gráfico de ouvintes por rádio ao longo do
// tempo (amostrado do Icecast, ver internal/icecastclient).
type ListenerPoint struct {
	Bucket    time.Time
	Genre     string
	Listeners float64
}

// HeatCell é uma célula do mapa de calor dia da semana × hora.
type HeatCell struct {
	Weekday int // 1 = segunda … 7 = domingo (ISODOW)
	Hour    int
	Count   int64
}

// GenreListenerStat resume a audiência de uma rádio no período.
type GenreListenerStat struct {
	Genre   string
	Avg     float64
	Peak    int64
	Hours   float64
	PrevAvg float64
}

// DayStat é um dia de destaque ("dias mais movimentados").
type DayStat struct {
	Day       time.Time
	Visitors  int64
	Pageviews int64
}

// MonthStat é uma linha do histórico mensal.
type MonthStat struct {
	Month         time.Time
	Visitors      int64
	Pageviews     int64
	ListenerHours float64
}

// PageOnline é uma página com visitantes online agora.
type PageOnline struct {
	Path  string
	Count int64
}

// LiveStats alimenta o painel "Ao vivo" (atualizado a cada 20s).
type LiveStats struct {
	Online    int64
	Pages     []PageOnline
	Listeners map[string]int64 // agora, por rádio
}
