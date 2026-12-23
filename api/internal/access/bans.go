package access

import (
	"context"
	"errors"
	"net/netip"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/somdomato/somdomato/api/models"
)

var (
	ErrBanIP      = errors.New("IP inválido")
	ErrBanRange   = errors.New("faixa inválida: use CIDR (200.1.2.0/24) ou início-fim (200.1.2.0-200.1.2.255)")
	ErrBanTooWide = errors.New("faixa ampla demais: o máximo é /8 em IPv4 e /16 em IPv6")
	ErrBanRegion  = errors.New("região inválida: use o país (BR) ou país-estado (BR-SP)")
	ErrBanScope   = errors.New("escolha site, stream ou ambos")
	ErrBanAgent   = errors.New("agente inválido: informe de 3 a 512 caracteres do User-Agent")
	ErrBanCommon  = errors.New("agente genérico demais: esse trecho aparece em vários navegadores comuns")
	ErrBanLocal   = errors.New("esse endereço é do próprio servidor")
)

var regionRe = regexp.MustCompile(`^[A-Z]{2}(-[A-Z0-9]{1,3})?$`)

// commonAgents são navegadores de públicos diferentes. Um trecho presente em
// mais de um deles bloquearia boa parte dos ouvintes.
var commonAgents = []string{
	"mozilla/5.0 (windows nt 10.0; win64; x64) applewebkit/537.36 (khtml, like gecko) chrome/143.0.0.0 safari/537.36",
	"mozilla/5.0 (linux; android 10; k) applewebkit/537.36 (khtml, like gecko) chrome/143.0.0.0 mobile safari/537.36",
	"mozilla/5.0 (iphone; cpu iphone os 18_5 like mac os x) applewebkit/605.1.15 (khtml, like gecko) version/18.5 mobile/15e148 safari/604.1",
	"mozilla/5.0 (macintosh; intel mac os x 10_15_7) applewebkit/605.1.15 (khtml, like gecko) version/18.5 safari/605.1.15",
	"mozilla/5.0 (windows nt 10.0; win64; x64; rv:145.0) gecko/20100101 firefox/145.0",
}

// lowerASCII baixa só A–Z, como o lower() da Cloudflare: todas as camadas
// comparam agentes do mesmo jeito.
func lowerASCII(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'A' && r <= 'Z' {
			return r + 'a' - 'A'
		}
		return r
	}, s)
}

func validAgent(v string) error {
	if len(v) < 3 || len(v) > maxUserAgent || !utf8.ValidString(v) || strings.ContainsFunc(v, unicode.IsControl) {
		return ErrBanAgent
	}
	hits := 0
	for _, ua := range commonAgents {
		if strings.Contains(ua, lowerASCII(v)) {
			hits++
		}
	}
	if hits > 1 {
		return ErrBanCommon
	}
	return nil
}

type rule struct {
	ban      models.AccessBan
	from, to netip.Addr // ip e range
	agent    string     // agent, em minúsculas
}

func parseRange(s string) (from, to netip.Addr, err error) {
	if a, b, ok := strings.Cut(s, "-"); ok {
		from, err = netip.ParseAddr(strings.TrimSpace(a))
		if err != nil {
			return from, to, ErrBanRange
		}
		to, err = netip.ParseAddr(strings.TrimSpace(b))
		from, to = from.Unmap(), to.Unmap()
		if err != nil || from.Zone() != "" || to.Zone() != "" || from.Is4() != to.Is4() || to.Less(from) {
			return from, to, ErrBanRange
		}
	} else {
		p, perr := netip.ParsePrefix(s)
		if perr != nil {
			return from, to, ErrBanRange
		}
		if p.Addr().Is4In6() {
			return from, to, ErrBanRange
		}
		from = p.Masked().Addr()
		to = lastAddr(p)
	}
	// Limite de segurança: mais que um /8 (IPv4) ou /16 (IPv6) derrubaria
	// boa parte da internet por engano.
	fb, tb := from.AsSlice(), to.AsSlice()
	if from.Is4() {
		if fb[0] != tb[0] {
			return from, to, ErrBanTooWide
		}
	} else if fb[0] != tb[0] || fb[1] != tb[1] {
		return from, to, ErrBanTooWide
	}
	return from, to, nil
}

func lastAddr(p netip.Prefix) netip.Addr {
	b := p.Masked().Addr().AsSlice()
	for i := p.Bits(); i < len(b)*8; i++ {
		b[i/8] |= 1 << (7 - i%8)
	}
	a, _ := netip.AddrFromSlice(b)
	return a
}

// compile valida e normaliza o ban (Value em forma canônica).
func compile(b models.AccessBan) (rule, error) {
	v := strings.TrimSpace(b.Value)
	r := rule{}
	if !b.Site && !b.Stream {
		return r, ErrBanScope
	}
	switch b.Kind {
	case models.BanIP:
		ip, err := netip.ParseAddr(v)
		if err != nil || ip.Zone() != "" || ip.IsUnspecified() {
			return r, ErrBanIP
		}
		ip = ip.Unmap()
		r.from, r.to = ip, ip
		v = ip.String()
	case models.BanRange:
		from, to, err := parseRange(v)
		if err != nil {
			return r, err
		}
		r.from, r.to = from, to
		if p, err := netip.ParsePrefix(v); err == nil {
			v = p.Masked().String()
		} else {
			v = from.String() + "-" + to.String()
		}
	case models.BanRegion:
		v = strings.ToUpper(v)
		if !regionRe.MatchString(v) {
			return r, ErrBanRegion
		}
	case models.BanAgent:
		if err := validAgent(v); err != nil {
			return r, err
		}
		r.agent = lowerASCII(v)
	default:
		return r, errors.New("tipo de banimento inválido")
	}
	if r.from.IsValid() && (r.from.IsLoopback() || r.to.IsLoopback()) {
		return r, ErrBanLocal
	}
	b.Value = v
	r.ban = b
	return r, nil
}

func (r rule) matches(ip netip.Addr, agent string, loc func() Location) bool {
	switch r.ban.Kind {
	case models.BanAgent:
		return strings.Contains(agent, r.agent)
	case models.BanRegion:
		l := loc()
		return r.ban.Value == l.CountryCode || r.ban.Value == l.RegionCode
	}
	return ip.Is4() == r.from.Is4() && !ip.Less(r.from) && !r.to.Less(ip)
}

// Banned diz se o IP ou o agente está banido do site ou da stream. Loopback nunca é
// banido: é o próprio servidor (Liquidsoap, retransmissão do TikTok).
func (s *Service) Banned(kind models.AccessKind, ip netip.Addr, userAgent string) bool {
	rules := s.rules.Load()
	if rules == nil || !ip.IsValid() || ip.IsLoopback() {
		return false
	}
	ip = ip.Unmap()
	agent := lowerASCII(userAgent)
	var cached *Location
	loc := func() Location { // só consulta a base se houver ban de região
		if cached == nil {
			l := s.Geo.Lookup(ip)
			cached = &l
		}
		return *cached
	}
	for _, r := range *rules {
		if (kind == models.AccessSite && r.ban.Site) || (kind == models.AccessStream && r.ban.Stream) {
			if r.matches(ip, agent, loc) {
				return true
			}
		}
	}
	return false
}

// Covers valida o ban e diz se ele atingiria este cliente (evita que o admin bana a
// si mesmo).
func (s *Service) Covers(b models.AccessBan, ip netip.Addr, userAgent string) (bool, error) {
	r, err := compile(b)
	if err != nil {
		return false, err
	}
	return r.matches(ip, lowerASCII(userAgent), func() Location { return s.Geo.Lookup(ip) }), nil
}

// ReloadBans recarrega as regras em memória; as checagens não vão ao banco.
func (s *Service) ReloadBans(ctx context.Context) error {
	bans, err := s.Bans(ctx)
	if err != nil {
		return err
	}
	rules := make([]rule, 0, len(bans))
	for _, b := range bans {
		r, err := compile(b)
		if err != nil {
			s.log.Error("ignorando ban inválido", "id", b.ID, "error", err)
			continue
		}
		rules = append(rules, r)
	}
	s.rules.Store(&rules)
	s.push.request()
	return nil
}

func (s *Service) Bans(ctx context.Context) ([]models.AccessBan, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, kind, value, label, ban_site, ban_stream, reason, created_by, created_at
		FROM access_bans ORDER BY created_at DESC, id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []models.AccessBan
	for rows.Next() {
		var b models.AccessBan
		if err := rows.Scan(&b.ID, &b.Kind, &b.Value, &b.Label, &b.Site, &b.Stream, &b.Reason, &b.CreatedBy, &b.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// AddBan grava o ban e o aplica na hora, inclusive derrubando quem já está
// ouvindo. Repetir um ban existente soma os escopos.
func (s *Service) AddBan(ctx context.Context, b models.AccessBan) error {
	r, err := compile(b)
	if err != nil {
		return err
	}
	b = r.ban
	if b.Kind == models.BanAgent {
		browser, os := ParseUserAgent(b.Value)
		b.Label = strings.Trim(browser+" · "+os, " ·")
	}
	if b.Kind == models.BanRegion {
		// Nome legível a partir de um acesso já visto dessa região.
		if err := s.pool.QueryRow(ctx, `
			SELECT COALESCE((
				SELECT CASE WHEN region_code = $1 THEN region || ', ' || country ELSE country END
				FROM access_sessions WHERE region_code = $1 OR country_code = $1
				ORDER BY last_seen_at DESC LIMIT 1), '')`, b.Value).Scan(&b.Label); err != nil {
			return err
		}
	}
	if _, err := s.pool.Exec(ctx, `
		INSERT INTO access_bans (kind, value, label, ban_site, ban_stream, reason, created_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		ON CONFLICT (kind, value) DO UPDATE SET
			ban_site = access_bans.ban_site OR EXCLUDED.ban_site,
			ban_stream = access_bans.ban_stream OR EXCLUDED.ban_stream,
			reason = COALESCE(NULLIF(EXCLUDED.reason, ''), access_bans.reason)`,
		b.Kind, b.Value, b.Label, b.Site, b.Stream, truncate(b.Reason, 200), b.CreatedBy); err != nil {
		return err
	}
	if err := s.ReloadBans(ctx); err != nil {
		return err
	}
	s.PollNow()
	return nil
}

func (s *Service) RemoveBan(ctx context.Context, id int64) error {
	if _, err := s.pool.Exec(ctx, `DELETE FROM access_bans WHERE id = $1`, id); err != nil {
		return err
	}
	return s.ReloadBans(ctx)
}
