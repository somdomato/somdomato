package access

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/somdomato/somdomato/api/models"
)

// Os bans valem na hora dentro da API. Este arquivo os leva também às camadas
// da frente — Nginx e Cloudflare —, que barram o cliente antes de ele chegar
// aqui. Falha numa delas nunca desfaz o ban: a API continua bloqueando.

const (
	pushInterval = 5 * time.Minute  // confere e corrige diferenças
	pushRetry    = 30 * time.Second // depois de uma falha
	nginxWait    = 15 * time.Second // espera pela confirmação do somdomato-bans
)

type pusher struct {
	wake chan struct{}

	bansFile, statusFile string
	cf                   *cloudflare

	mu       sync.Mutex
	status   models.PushStatus
	onChange func()
}

// request antecipa a próxima sincronização (não bloqueia).
func (p *pusher) request() {
	select {
	case p.wake <- struct{}{}:
	default:
	}
}

func (p *pusher) set(update func(*models.PushStatus)) {
	p.mu.Lock()
	before := p.status
	update(&p.status)
	after, fn := p.status, p.onChange
	p.mu.Unlock()
	before.Nginx.At, before.Cloudflare.At = after.Nginx.At, after.Cloudflare.At
	if before != after && fn != nil {
		fn()
	}
}

// PushConfig liga as camadas externas; campo vazio deixa a camada desligada.
type PushConfig struct {
	BansFile   string // lido pelo serviço root somdomato-bans
	StatusFile string // resposta dele
	CFToken    string
	CFZoneID   string
	RadioHost  string // onde valem os bans da stream
}

// ConfigurePush deve ser chamado antes de Run.
func (s *Service) ConfigurePush(c PushConfig) {
	s.push.status = models.PushStatus{Nginx: models.LayerStatus{State: models.LayerOff}, Cloudflare: models.LayerStatus{State: models.LayerOff}}
	if c.BansFile != "" && c.StatusFile != "" {
		s.push.bansFile, s.push.statusFile = c.BansFile, c.StatusFile
		s.push.status.Nginx.State = models.LayerPending
	}
	if c.CFToken != "" && c.CFZoneID != "" {
		s.push.cf = newCloudflare(c.CFToken, c.CFZoneID, c.RadioHost)
		s.push.status.Cloudflare.State = models.LayerPending
	}
}

// OnPushChange registra o aviso de mudança de situação (painel ao vivo).
func (s *Service) OnPushChange(fn func()) {
	s.push.mu.Lock()
	defer s.push.mu.Unlock()
	s.push.onChange = fn
}

func (s *Service) PushStatus() models.PushStatus {
	s.push.mu.Lock()
	defer s.push.mu.Unlock()
	return s.push.status
}

func (s *Service) runPush(ctx context.Context) {
	if s.push.bansFile == "" && s.push.cf == nil {
		return
	}
	for {
		wait := pushInterval
		if rules := s.rules.Load(); rules == nil {
			// Sem a lista carregada, sincronizar apagaria os bans da frente.
			if err := s.ReloadBans(ctx); err != nil && ctx.Err() == nil {
				s.log.Error("carregando banimentos", "error", err)
			}
			wait = pushRetry
		} else if !s.pushAll(ctx, *rules) {
			wait = pushRetry
		}
		select {
		case <-ctx.Done():
			return
		case <-s.push.wake:
		case <-time.After(wait):
		}
	}
}

func (s *Service) pushAll(ctx context.Context, rules []rule) bool {
	var wg sync.WaitGroup
	okNginx, okCF := true, true
	if s.push.bansFile != "" {
		wg.Go(func() {
			err := s.push.pushNginx(ctx, renderBans(rules))
			okNginx = s.finishLayer(ctx, "nginx", err, "", func(p *models.PushStatus) *models.LayerStatus { return &p.Nginx })
		})
	}
	if s.push.cf != nil {
		wg.Go(func() {
			detail, err := s.push.cf.sync(ctx, rules)
			okCF = s.finishLayer(ctx, "cloudflare", err, detail, func(p *models.PushStatus) *models.LayerStatus { return &p.Cloudflare })
		})
	}
	wg.Wait()
	return okNginx && okCF
}

func (s *Service) finishLayer(ctx context.Context, name string, err error, detail string, layer func(*models.PushStatus) *models.LayerStatus) bool {
	if ctx.Err() != nil {
		return false
	}
	st := models.LayerStatus{State: models.LayerOK, Detail: detail, At: time.Now()}
	if err != nil {
		s.log.Error("aplicando banimentos", "camada", name, "error", err)
		st.State, st.Detail = models.LayerError, err.Error()
	}
	s.push.set(func(p *models.PushStatus) { *layer(p) = st })
	return err == nil
}

func scopes(b models.AccessBan) string {
	switch {
	case b.Site && b.Stream:
		return "site,stream"
	case b.Site:
		return "site"
	}
	return "stream"
}

// renderBans monta o arquivo lido pelo somdomato-bans: uma linha
// "tipo escopo valor" por item. São só dados: quem escreve configuração do
// Nginx é o serviço root, depois de validar cada linha. Região fica de fora
// porque o Nginx não tem a base GeoIP; quem a aplica é a API.
func renderBans(rules []rule) []byte {
	var b bytes.Buffer
	for _, r := range rules {
		switch r.ban.Kind {
		case models.BanIP, models.BanRange:
			for _, p := range prefixes(r.from, r.to) {
				fmt.Fprintf(&b, "ip %s %s\n", scopes(r.ban), p)
			}
		case models.BanAgent:
			fmt.Fprintf(&b, "agent %s %s\n", scopes(r.ban), hex.EncodeToString([]byte(r.agent)))
		}
	}
	return b.Bytes()
}

// prefixes cobre o intervalo from–to com o menor número de blocos CIDR.
func prefixes(from, to netip.Addr) []netip.Prefix {
	var out []netip.Prefix
	for {
		bits := from.BitLen()
		for bits > 0 {
			p := netip.PrefixFrom(from, bits-1)
			if p.Masked().Addr() != from || to.Less(lastAddr(p)) {
				break
			}
			bits--
		}
		p := netip.PrefixFrom(from, bits)
		out = append(out, p)
		last := lastAddr(p)
		if !last.Less(to) {
			return out
		}
		from = last.Next()
	}
}

type nginxStatus struct {
	SHA256 string `json:"sha256"`
	OK     bool   `json:"ok"`
	Error  string `json:"error"`
}

// pushNginx grava a lista e espera o somdomato-bans confirmar exatamente
// aquele conteúdo.
func (p *pusher) pushNginx(ctx context.Context, data []byte) error {
	sum := sha256.Sum256(data)
	want := hex.EncodeToString(sum[:])
	applied := func() (bool, error) {
		raw, err := os.ReadFile(p.statusFile)
		if err != nil {
			return false, nil // ainda não rodou
		}
		var st nginxStatus
		if json.Unmarshal(raw, &st) != nil || st.SHA256 != want {
			return false, nil
		}
		if !st.OK {
			return false, errors.New(st.Error)
		}
		return true, nil
	}
	if current, err := os.ReadFile(p.bansFile); err == nil && bytes.Equal(current, data) {
		if ok, _ := applied(); ok {
			return nil
		}
	}
	// Regravar mesmo sem diferença: é o que dispara o serviço de novo.
	p.set(func(s *models.PushStatus) { s.Nginx.State, s.Nginx.Detail = models.LayerPending, "" })
	started := time.Now()
	if err := writeAtomic(p.bansFile, data); err != nil {
		return err
	}
	t := time.NewTicker(250 * time.Millisecond)
	defer t.Stop()
	for time.Since(started) < nginxWait {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-t.C:
		}
		// Um erro anterior à gravação é da tentativa passada.
		if info, err := os.Stat(p.statusFile); err != nil || info.ModTime().Before(started) {
			continue
		}
		if ok, err := applied(); ok || err != nil {
			return err
		}
	}
	return errors.New("o serviço somdomato-bans não respondeu")
}

func writeAtomic(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".bans-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
