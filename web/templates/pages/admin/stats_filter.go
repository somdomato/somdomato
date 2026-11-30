package admin

import (
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/somdomato/somdomato/api/config"
	"github.com/somdomato/somdomato/api/models"
)

// StatsFilter é o estado completo de /admin/estatisticas: período,
// agrupamento, comparação, rádio, busca/ordenação/paginação da tabela de
// páginas e a página do histórico mensal. É serializado na URL e num cookie
// (ver handleAdminStats) para que a tela volte exatamente como foi deixada.
type StatsFilter struct {
	Period  models.Period
	From    string // AAAA-MM-DD, só em "personalizado"
	To      string
	Gran    models.Granularity
	Compare bool
	Radio   string // gênero ou "" para todas
	Query   string
	Sort    models.PageSort
	PerPage int
	Page    int
	MPage   int
}

const dateLayout = "2006-01-02"

var statsPerPageOptions = []int{10, 15, 25, 50, 100}

// DefaultStatsFilter: "este mês" comparado com o mesmo trecho do mês anterior.
func DefaultStatsFilter() StatsFilter {
	return StatsFilter{
		Period:  models.PeriodThisMonth,
		Gran:    models.GranAuto,
		Compare: true,
		Sort:    models.SortClicks,
		PerPage: 15,
		Page:    1,
		MPage:   1,
	}
}

// ParseStatsFilter lê o filtro de uma query string, caindo nos padrões
// para valores ausentes ou inválidos.
func ParseStatsFilter(v url.Values) StatsFilter {
	f := DefaultStatsFilter()
	if p, ok := models.ParsePeriod(v.Get("periodo")); ok {
		f.Period = p
	}
	if f.Period == models.PeriodCustom {
		if _, err := time.Parse(dateLayout, v.Get("de")); err == nil {
			f.From = v.Get("de")
		}
		if _, err := time.Parse(dateLayout, v.Get("ate")); err == nil {
			f.To = v.Get("ate")
		}
	}
	if g, ok := models.ParseGranularity(v.Get("agrupar")); ok {
		f.Gran = g
	}
	// O checkbox manda "comparar=1" quando marcado e um hidden "comparar=0"
	// sempre — vale o "1" se ele existir.
	if vals, ok := v["comparar"]; ok {
		f.Compare = false
		for _, c := range vals {
			if c == "1" {
				f.Compare = true
			}
		}
	}
	if r := v.Get("radio"); r != "" && config.IsValidGenre(r) {
		f.Radio = r
	}
	f.Query = strings.TrimSpace(v.Get("q"))
	if len(f.Query) > 100 {
		f.Query = f.Query[:100]
	}
	if s := v.Get("ordem"); models.IsValidPageSort(s) {
		f.Sort = models.PageSort(s)
	}
	if n, _ := strconv.Atoi(v.Get("por_pagina")); validPerPage(n) {
		f.PerPage = n
	}
	if n, _ := strconv.Atoi(v.Get("page")); n > 1 {
		f.Page = n
	}
	if n, _ := strconv.Atoi(v.Get("mpage")); n > 1 {
		f.MPage = n
	}
	return f
}

func validPerPage(n int) bool {
	for _, o := range statsPerPageOptions {
		if o == n {
			return true
		}
	}
	return false
}

// Values serializa só o que difere do padrão (URLs curtas).
func (f StatsFilter) Values() url.Values {
	d := DefaultStatsFilter()
	v := url.Values{}
	if f.Period != d.Period {
		v.Set("periodo", string(f.Period))
	}
	if f.Period == models.PeriodCustom {
		if f.From != "" {
			v.Set("de", f.From)
		}
		if f.To != "" {
			v.Set("ate", f.To)
		}
	}
	if f.Gran != d.Gran {
		v.Set("agrupar", string(f.Gran))
	}
	if !f.Compare {
		v.Set("comparar", "0")
	}
	if f.Radio != "" {
		v.Set("radio", f.Radio)
	}
	if f.Query != "" {
		v.Set("q", f.Query)
	}
	if f.Sort != d.Sort {
		v.Set("ordem", string(f.Sort))
	}
	if f.PerPage != d.PerPage {
		v.Set("por_pagina", strconv.Itoa(f.PerPage))
	}
	if f.Page > 1 {
		v.Set("page", strconv.Itoa(f.Page))
	}
	if f.MPage > 1 {
		v.Set("mpage", strconv.Itoa(f.MPage))
	}
	return v
}

// URL é o endereço canônico deste estado.
func (f StatsFilter) URL() string {
	if q := f.Values().Encode(); q != "" {
		return "/admin/estatisticas?" + q
	}
	return "/admin/estatisticas"
}

func (f StatsFilter) WithPage(n int) StatsFilter  { f.Page = n; return f }
func (f StatsFilter) WithMPage(n int) StatsFilter { f.MPage = n; return f }

// CSVURL exporta a tabela de páginas com os filtros atuais.
func (f StatsFilter) CSVURL() string {
	v := f.Values()
	v.Del("page")
	v.Del("mpage")
	if q := v.Encode(); q != "" {
		return "/admin/estatisticas.csv?" + q
	}
	return "/admin/estatisticas.csv"
}

// CustomDates converte as datas do período personalizado.
func (f StatsFilter) CustomDates() (from, to time.Time) {
	from, _ = time.ParseInLocation(dateLayout, f.From, models.StatsLocation)
	to, _ = time.ParseInLocation(dateLayout, f.To, models.StatsLocation)
	return from, to
}
