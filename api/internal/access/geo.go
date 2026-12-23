package access

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/oschwald/maxminddb-golang/v2"
)

const (
	geoDownloadURL = "https://download.maxmind.com/geoip/databases/GeoLite2-City/download?suffix=tar.gz"
	// A MaxMind publica a GeoLite2 duas vezes por semana.
	geoMaxAge        = 4 * 24 * time.Hour
	geoCheckInterval = 6 * time.Hour
	geoMaxSize       = 512 << 20
)

// Location é a localização aproximada de um IP. Campos vazios = desconhecido.
type Location struct {
	CountryCode string // BR
	Country     string // Brasil
	RegionCode  string // BR-SP (ISO 3166-2)
	Region      string // São Paulo
	City        string
}

// Geo consulta a base GeoLite2-City e a mantém atualizada quando há
// credenciais. Sem base, Lookup devolve Location{} e o resto funciona.
type Geo struct {
	path, accountID, licenseKey, url string
	log                              *slog.Logger

	mu sync.RWMutex // o Close do reader desfaz o mmap: não pode haver leitura em curso
	db *maxminddb.Reader
}

func NewGeo(path, accountID, licenseKey string, log *slog.Logger) *Geo {
	g := &Geo{path: path, accountID: accountID, licenseKey: licenseKey, url: geoDownloadURL, log: log}
	if err := g.load(); err != nil && !errors.Is(err, os.ErrNotExist) {
		log.Error("abrindo base GeoLite2", "error", err)
	}
	return g
}

// Ready informa se há uma base carregada.
func (g *Geo) Ready() bool {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.db != nil
}

func (g *Geo) load() error {
	db, err := maxminddb.Open(g.path)
	if err != nil {
		return err
	}
	g.mu.Lock()
	old := g.db
	g.db = db
	if old != nil {
		_ = old.Close()
	}
	g.mu.Unlock()
	return nil
}

type geoNames struct {
	PT string `maxminddb:"pt-BR"`
	EN string `maxminddb:"en"`
}

func (n geoNames) String() string {
	if n.PT != "" {
		return n.PT
	}
	return n.EN
}

type geoPlace struct {
	ISO   string   `maxminddb:"iso_code"`
	Names geoNames `maxminddb:"names"`
}

func (g *Geo) Lookup(ip netip.Addr) Location {
	g.mu.RLock()
	defer g.mu.RUnlock()
	if g.db == nil {
		return Location{}
	}
	var rec struct {
		Country      geoPlace   `maxminddb:"country"`
		Subdivisions []geoPlace `maxminddb:"subdivisions"`
		City         geoPlace   `maxminddb:"city"`
	}
	if err := g.db.Lookup(ip).Decode(&rec); err != nil {
		return Location{}
	}
	l := Location{CountryCode: rec.Country.ISO, Country: rec.Country.Names.String(), City: rec.City.Names.String()}
	if len(rec.Subdivisions) > 0 {
		s := rec.Subdivisions[0]
		l.Region = s.Names.String()
		if s.ISO != "" && l.CountryCode != "" {
			l.RegionCode = l.CountryCode + "-" + s.ISO
		}
	}
	return l
}

// Run baixa a base quando ela falta ou envelhece. Sem credenciais, só usa o
// arquivo que já existir em GEOIP_DB_PATH.
func (g *Geo) Run(ctx context.Context) {
	if g.accountID == "" || g.licenseKey == "" {
		if !g.Ready() {
			g.log.Warn("GeoLite2 indisponível — configure MAXMIND_ACCOUNT_ID e MAXMIND_LICENSE_KEY para ver e banir regiões")
		}
		return
	}
	t := time.NewTicker(geoCheckInterval)
	defer t.Stop()
	for {
		if st, err := os.Stat(g.path); err != nil || !g.Ready() || time.Since(st.ModTime()) > geoMaxAge {
			if err := g.update(ctx); err != nil {
				g.log.Error("atualizando base GeoLite2", "error", err)
			} else {
				g.log.Info("base GeoLite2 atualizada", "path", g.path)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (g *Geo) update(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, g.url, nil)
	if err != nil {
		return err
	}
	// O net/http descarta o Authorization no redirect para outro domínio.
	req.SetBasicAuth(g.accountID, g.licenseKey)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("MaxMind respondeu %s", resp.Status)
	}
	gz, err := gzip.NewReader(resp.Body)
	if err != nil {
		return err
	}
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if err != nil {
			return fmt.Errorf("procurando .mmdb no pacote: %w", err)
		}
		if h.Typeflag == tar.TypeReg && strings.HasSuffix(h.Name, ".mmdb") {
			break
		}
	}

	if err := os.MkdirAll(filepath.Dir(g.path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(g.path), ".geolite2-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // após o rename não existe mais
	n, err := io.Copy(tmp, io.LimitReader(tr, geoMaxSize+1))
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	if n > geoMaxSize {
		return errors.New("base maior que o limite")
	}
	// Só substitui a base atual por um arquivo que abre de verdade.
	check, err := maxminddb.Open(tmp.Name())
	if err != nil {
		return fmt.Errorf("base baixada inválida: %w", err)
	}
	_ = check.Close()
	if err := os.Rename(tmp.Name(), g.path); err != nil {
		return err
	}
	return g.load()
}
