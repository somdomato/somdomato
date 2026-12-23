package access

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/somdomato/somdomato/api/models"
)

const (
	cfPhase = "http_request_firewall_custom"
	// cfRef identifica a nossa regra; as demais da zona nunca são tocadas.
	cfRef = "somdomato_bans"
	// cfMaxExpression é o limite da Cloudflare para uma expressão.
	cfMaxExpression = 4096
)

var errCFNotFound = errors.New("não encontrado")

// cloudflare mantém uma única regra de WAF (o plano gratuito tem cinco) com
// todos os bans. Só tem efeito nos registros DNS com o proxy ligado.
type cloudflare struct {
	base, token, zone, radioHost string
	client                       *http.Client
}

func newCloudflare(token, zone, radioHost string) *cloudflare {
	return &cloudflare{
		base: "https://api.cloudflare.com/client/v4", token: token, zone: zone, radioHost: radioHost,
		client: &http.Client{Timeout: 15 * time.Second},
	}
}

type cfRule struct {
	ID          string `json:"id,omitempty"`
	Ref         string `json:"ref"`
	Description string `json:"description"`
	Expression  string `json:"expression"`
	Action      string `json:"action"`
	Enabled     bool   `json:"enabled"`
}

type cfRuleset struct {
	ID    string   `json:"id"`
	Rules []cfRule `json:"rules"`
}

func (c *cloudflare) do(ctx context.Context, method, path string, body, out any) error {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+"/zones/"+c.zone+"/rulesets"+path, rd)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return errCFNotFound
	}
	var env struct {
		Success bool            `json:"success"`
		Result  json.RawMessage `json:"result"`
		Errors  []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	err = json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&env)
	if resp.StatusCode >= 300 {
		if len(env.Errors) > 0 {
			return fmt.Errorf("%s: %s", resp.Status, truncate(env.Errors[0].Message, 200))
		}
		return errors.New(resp.Status)
	}
	if err != nil {
		return fmt.Errorf("resposta inesperada: %w", err)
	}
	if !env.Success {
		return errors.New("a API da Cloudflare recusou a operação")
	}
	if out != nil {
		return json.Unmarshal(env.Result, out)
	}
	return nil
}

func (c *cloudflare) sync(ctx context.Context, rules []rule) (detail string, err error) {
	expr, skipped, overflow := cfExpression(rules, c.radioHost)
	var notes []string
	if skipped > 0 {
		notes = append(notes, fmt.Sprintf("%d por estado só na API (exige plano Business)", skipped))
	}
	if overflow > 0 {
		notes = append(notes, fmt.Sprintf("%d mais antigos não couberam na regra", overflow))
	}
	detail = strings.Join(notes, "; ")

	var set cfRuleset
	err = c.do(ctx, http.MethodGet, "/phases/"+cfPhase+"/entrypoint", nil, &set)
	missing := errors.Is(err, errCFNotFound)
	if err != nil && !missing {
		return "", err
	}
	want := cfRule{Ref: cfRef, Description: "Som do Mato: banimentos (gerida pelo painel)", Expression: expr, Action: "block", Enabled: true}
	if missing {
		if expr == "" {
			return detail, nil
		}
		return detail, c.do(ctx, http.MethodPost, "", map[string]any{
			"name": "default", "kind": "zone", "phase": cfPhase, "rules": []cfRule{want},
		}, nil)
	}
	path := "/" + set.ID + "/rules"
	for _, r := range set.Rules {
		if r.Ref != cfRef {
			continue
		}
		path += "/" + r.ID
		if expr == "" {
			return detail, c.do(ctx, http.MethodDelete, path, nil, nil)
		}
		if r.Expression == expr && r.Enabled && r.Action == "block" {
			return detail, nil
		}
		return detail, c.do(ctx, http.MethodPatch, path, want, nil)
	}
	if expr == "" {
		return detail, nil
	}
	return detail, c.do(ctx, http.MethodPost, path, want, nil)
}

func cfString(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

// cfGroup reúne as condições de um escopo.
type cfGroup struct{ ips, countries, agents []string }

func (g cfGroup) expr() string {
	var parts []string
	if len(g.ips) > 0 {
		parts = append(parts, "ip.src in {"+strings.Join(g.ips, " ")+"}")
	}
	if len(g.countries) > 0 {
		parts = append(parts, "ip.src.country in {"+strings.Join(g.countries, " ")+"}")
	}
	for _, a := range g.agents {
		parts = append(parts, "lower(http.user_agent) contains "+a)
	}
	return strings.Join(parts, " or ")
}

// cfExpression monta a expressão. rules vem do mais novo para o mais antigo;
// se não couber, ficam os mais novos. Quem tem cookie de sessão passa: a
// Cloudflare não sabe validá-lo, e a API barra os falsos logo atrás.
func cfExpression(rules []rule, radioHost string) (expr string, skipped, overflow int) {
	var both, site, stream cfGroup
	build := func() string {
		host := cfString(radioHost)
		var parts []string
		if e := both.expr(); e != "" {
			parts = append(parts, e)
		}
		if e := site.expr(); e != "" {
			parts = append(parts, "(http.host ne "+host+" and ("+e+"))")
		}
		if e := stream.expr(); e != "" {
			parts = append(parts, "(http.host eq "+host+" and ("+e+"))")
		}
		if len(parts) == 0 {
			return ""
		}
		return `not http.cookie contains "sdm_session=" and (` + strings.Join(parts, " or ") + ")"
	}
	for _, r := range rules {
		g := &both
		if !r.ban.Stream {
			g = &site
		} else if !r.ban.Site {
			g = &stream
		}
		old := *g
		switch r.ban.Kind {
		case models.BanIP:
			g.ips = append(g.ips, r.from.String())
		case models.BanRange:
			for _, p := range prefixes(r.from, r.to) {
				g.ips = append(g.ips, p.String())
			}
		case models.BanRegion:
			if len(r.ban.Value) != 2 {
				skipped++
				continue
			}
			g.countries = append(g.countries, cfString(r.ban.Value))
		case models.BanAgent:
			g.agents = append(g.agents, cfString(r.agent))
		}
		if e := build(); len(e) <= cfMaxExpression {
			expr = e
		} else {
			*g = old
			overflow++
		}
	}
	return expr, skipped, overflow
}
