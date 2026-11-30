package admin

import (
	"encoding/json"
	"fmt"
	"html"
	"math"
	"strings"

	"github.com/a-h/templ"
)

// Gráficos de linha em SVG puro, renderizados no servidor — nenhuma lib de
// gráficos no cliente. Os valores vão junto num data-chart (JSON) e o
// static/js/stats.js (~poucos KB) desenha a guia vertical e o tooltip ao
// pairar/tocar no gráfico.

type chartSeries struct {
	Label  string    `json:"label"`
	Color  string    `json:"color"`
	Values []float64 `json:"values"`
	// Dashed: série do período anterior (comparação), desenhada tracejada
	// e mais apagada.
	Dashed bool `json:"dashed,omitempty"`
	// Tips: rótulos próprios desta série no tooltip (ex.: as datas do
	// período anterior); vazio usa os rótulos do eixo X.
	Tips []string `json:"tips,omitempty"`
	// Decimals: casas decimais no tooltip (médias de ouvintes).
	Decimals int `json:"decimals,omitempty"`
}

type chartPayload struct {
	Tips   []string      `json:"tips"`
	Series []chartSeries `json:"series"`
	PadL   float64       `json:"padL"`
	PadR   float64       `json:"padR"`
	Width  float64       `json:"width"`
}

const (
	chartWidth   = 720.0
	chartHeight  = 240.0
	chartPadL    = 44.0
	chartPadR    = 14.0
	chartPadT    = 14.0
	chartPadB    = 26.0
	chartMaxXTix = 8
)

// lineChart desenha um gráfico de linha com uma ou mais séries alinhadas
// pelos mesmos índices. xLabels são os rótulos curtos do eixo X; tips, os
// rótulos completos mostrados no tooltip. A primeira série ganha uma área
// preenchida suave.
func lineChart(series []chartSeries, xLabels, tips []string) templ.Component {
	n := len(xLabels)
	if n == 0 {
		return emptyChart()
	}

	max := 0.0
	for _, s := range series {
		for _, v := range s.Values {
			max = math.Max(max, v)
		}
	}
	max = niceCeil(max)

	plotW := chartWidth - chartPadL - chartPadR
	plotH := chartHeight - chartPadT - chartPadB
	stepX := 0.0
	if n > 1 {
		stepX = plotW / float64(n-1)
	}
	toXY := func(i int, v float64) (float64, float64) {
		x := chartPadL + stepX*float64(i)
		if n == 1 {
			x = chartPadL + plotW/2
		}
		return x, chartPadT + plotH - (v/max)*plotH
	}

	var b strings.Builder
	payload, _ := json.Marshal(chartPayload{Tips: tips, Series: series, PadL: chartPadL, PadR: chartPadR, Width: chartWidth})
	fmt.Fprintf(&b, `<div class="js-chart relative select-none" data-chart="%s">`, html.EscapeString(string(payload)))
	fmt.Fprintf(&b, `<svg viewBox="0 0 %g %g" class="block h-auto w-full overflow-visible" role="img">`, chartWidth, chartHeight)

	// Grade horizontal em 5 linhas + rótulo do eixo Y.
	for i := 0; i <= 4; i++ {
		frac := float64(i) / 4
		y := chartPadT + plotH*(1-frac)
		fmt.Fprintf(&b, `<line x1="%g" y1="%.1f" x2="%g" y2="%.1f" stroke="currentColor" stroke-opacity="%s"/>`,
			chartPadL, y, chartWidth-chartPadR, y, map[bool]string{true: "0.18", false: "0.06"}[i == 0])
		fmt.Fprintf(&b, `<text x="%g" y="%.1f" font-size="10" fill="currentColor" fill-opacity="0.45" text-anchor="end">%s</text>`,
			chartPadL-6, y+3, html.EscapeString(formatCompact(max*frac)))
	}

	// Rótulos do eixo X — no máximo chartMaxXTix, igualmente espaçados.
	tickEvery := 1
	if n > chartMaxXTix {
		tickEvery = (n + chartMaxXTix - 1) / chartMaxXTix
	}
	for i, label := range xLabels {
		if i%tickEvery != 0 {
			continue
		}
		x, _ := toXY(i, 0)
		anchor := "middle"
		if i == 0 && n > 1 {
			anchor = "start"
		}
		fmt.Fprintf(&b, `<text x="%.1f" y="%g" font-size="10" fill="currentColor" fill-opacity="0.45" text-anchor="%s">%s</text>`,
			x, chartHeight-6, anchor, html.EscapeString(label))
	}

	// Séries tracejadas (comparação) primeiro, para ficarem atrás.
	ordered := make([]chartSeries, 0, len(series))
	for _, s := range series {
		if s.Dashed {
			ordered = append(ordered, s)
		}
	}
	for _, s := range series {
		if !s.Dashed {
			ordered = append(ordered, s)
		}
	}

	// Área preenchida só com poucas séries: com 5 rádios ela vira um borrão.
	solid := 0
	for _, s := range series {
		if !s.Dashed {
			solid++
		}
	}
	filled := solid > 2
	for _, s := range ordered {
		if len(s.Values) == 0 {
			continue
		}
		var path strings.Builder
		for i, v := range s.Values {
			if i >= n {
				break
			}
			x, y := toXY(i, v)
			if i == 0 {
				fmt.Fprintf(&path, "M%.1f,%.1f", x, y)
			} else {
				fmt.Fprintf(&path, " L%.1f,%.1f", x, y)
			}
		}
		if !s.Dashed && !filled && n > 1 {
			filled = true
			lastX, _ := toXY(min(len(s.Values), n)-1, 0)
			firstX, baseY := toXY(0, 0)
			fmt.Fprintf(&b, `<path d="%s L%.1f,%.1f L%.1f,%.1f Z" fill="%s" fill-opacity="0.10" stroke="none"/>`,
				path.String(), lastX, baseY, firstX, baseY, s.Color)
		}
		if s.Dashed {
			fmt.Fprintf(&b, `<path d="%s" fill="none" stroke="%s" stroke-opacity="0.55" stroke-width="1.5" stroke-dasharray="4 4" stroke-linejoin="round" vector-effect="non-scaling-stroke"/>`,
				path.String(), s.Color)
		} else {
			fmt.Fprintf(&b, `<path d="%s" fill="none" stroke="%s" stroke-width="2" stroke-linejoin="round" stroke-linecap="round" vector-effect="non-scaling-stroke"/>`,
				path.String(), s.Color)
		}
		if n == 1 {
			x, y := toXY(0, s.Values[0])
			fmt.Fprintf(&b, `<circle cx="%.1f" cy="%.1f" r="3.5" fill="%s"/>`, x, y, s.Color)
		}
	}

	// Camada de interação (preenchida pelo stats.js).
	fmt.Fprintf(&b, `<line class="js-chart-guide" x1="0" x2="0" y1="%g" y2="%g" stroke="currentColor" stroke-opacity="0.35" stroke-dasharray="2 3" visibility="hidden" vector-effect="non-scaling-stroke"/>`,
		chartPadT, chartPadT+plotH)
	fmt.Fprintf(&b, `<g class="js-chart-dots" data-pad-t="%g" data-plot-h="%g" data-max="%g"></g>`, chartPadT, plotH, max)
	fmt.Fprintf(&b, `<rect class="js-chart-hit" x="%g" y="0" width="%g" height="%g" fill="transparent"/>`,
		chartPadL-stepX/2, plotW+stepX, chartHeight)
	b.WriteString(`</svg>`)
	b.WriteString(`<div class="js-chart-tip pointer-events-none absolute left-0 top-0 z-10 hidden min-w-40 rounded-lg border border-white/10 bg-surface/95 px-3 py-2 text-xs shadow-xl shadow-black/40 backdrop-blur"></div>`)
	b.WriteString(`</div>`)

	if len(series) > 1 {
		b.WriteString(`<div class="mt-3 flex flex-wrap gap-x-4 gap-y-1 text-xs text-neutral-400">`)
		for _, s := range series {
			swatch := fmt.Sprintf(`<span class="inline-block h-2 w-2 rounded-full" style="background:%s"></span>`, s.Color)
			if s.Dashed {
				swatch = fmt.Sprintf(`<span class="inline-block w-3 border-t-2 border-dashed opacity-60" style="border-color:%s"></span>`, s.Color)
			}
			fmt.Fprintf(&b, `<span class="inline-flex items-center gap-1.5">%s%s</span>`, swatch, html.EscapeString(s.Label))
		}
		b.WriteString(`</div>`)
	}

	return templ.Raw(b.String())
}

func emptyChart() templ.Component {
	return templ.Raw(`<div class="flex h-[240px] items-center justify-center text-sm text-neutral-500">Sem dados suficientes ainda.</div>`)
}

// niceCeil arredonda o máximo do eixo Y para um valor "redondo" (1, 2, 2.5,
// 5 × 10^n), divisível em 4 faixas da grade.
func niceCeil(v float64) float64 {
	if v <= 0 {
		return 4
	}
	exp := math.Pow(10, math.Floor(math.Log10(v)))
	for _, m := range []float64{1, 2, 2.5, 4, 5, 8, 10} {
		if m*exp >= v {
			return m * exp
		}
	}
	return 10 * exp
}

// formatCompact formata valores do eixo Y: 1.234 → "1,2 mil".
func formatCompact(v float64) string {
	switch {
	case v >= 1_000_000:
		return strings.Replace(fmt.Sprintf("%.1f mi", v/1_000_000), ".", ",", 1)
	case v >= 10_000:
		return fmt.Sprintf("%.0f mil", v/1000)
	case v >= 1000:
		return strings.Replace(fmt.Sprintf("%.1f mil", v/1000), ".", ",", 1)
	case v == math.Trunc(v):
		return fmt.Sprintf("%d", int64(v))
	default:
		return strings.Replace(fmt.Sprintf("%.1f", v), ".", ",", 1)
	}
}
