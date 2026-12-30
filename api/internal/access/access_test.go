package access

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/somdomato/somdomato/api/internal/db"
	"github.com/somdomato/somdomato/api/models"
)

// Base de exemplo publicada pela MaxMind (github.com/maxmind/MaxMind-DB).
const testDB = "testdata/GeoIP2-City-Test.mmdb"

const chromeWin = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/143.0.0.0 Safari/537.36"

func ip(s string) netip.Addr { return netip.MustParseAddr(s) }

func TestParseUserAgent(t *testing.T) {
	for _, c := range []struct{ ua, browser, os string }{
		{chromeWin, "Chrome 143", "Windows 10/11"},
		{chromeWin + " Edg/143.0.0.0", "Edge 143", "Windows 10/11"},
		{"Mozilla/5.0 (iPhone; CPU iPhone OS 18_1 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.1 Mobile/15E148 Safari/604.1", "Safari 18", "iOS 18.1"},
		{"Mozilla/5.0 (Linux; Android 10; K) AppleWebKit/537.36 (KHTML, like Gecko) SamsungBrowser/27.0 Chrome/125.0.0.0 Mobile Safari/537.36", "Samsung Internet 27", "Android 10"},
		{"Mozilla/5.0 (X11; Linux x86_64; rv:140.0) Gecko/20100101 Firefox/140.0", "Firefox 140", "Linux"},
		{"VLC/3.0.20 LibVLC/3.0.20", "VLC 3", ""},
		{"Mozilla/5.0 (Linux; Android 6.0.1) AppleWebKit/537.36 Chrome/120.0 Mobile Safari/537.36 (compatible; Googlebot/2.1)", "Googlebot", "Android 6"},
		{"Mozilla/5.0 (compatible; AhrefsBot/7.0)", "Robô", ""},
		{"", "", ""},
	} {
		if b, o := ParseUserAgent(c.ua); b != c.browser || o != c.os {
			t.Errorf("%q = %q, %q; quero %q, %q", c.ua, b, o, c.browser, c.os)
		}
	}
}

func newTestService(t *testing.T, bans ...models.AccessBan) *Service {
	t.Helper()
	s := New(nil, NewGeo(testDB, "", "", slog.Default()), "", "", slog.Default())
	rules := []rule{}
	for _, b := range bans {
		r, err := compile(b)
		if err != nil {
			t.Fatal(err)
		}
		rules = append(rules, r)
	}
	s.rules.Store(&rules)
	return s
}

func TestBanned(t *testing.T) {
	s := newTestService(t,
		models.AccessBan{Kind: models.BanIP, Value: "200.1.2.3", Site: true},
		models.AccessBan{Kind: models.BanRange, Value: "201.5.6.7/24", Site: true, Stream: true},
		models.AccessBan{Kind: models.BanRange, Value: "177.0.0.10 - 177.0.0.20", Stream: true},
		models.AccessBan{Kind: models.BanRange, Value: "2804:14c::/48", Site: true},
		models.AccessBan{Kind: models.BanRegion, Value: "gb-eng", Site: true},
		models.AccessBan{Kind: models.BanRegion, Value: "SE", Stream: true},
	)
	for _, c := range []struct {
		kind models.AccessKind
		ip   string
		want bool
	}{
		{models.AccessSite, "200.1.2.3", true},
		{models.AccessStream, "200.1.2.3", false},
		{models.AccessSite, "::ffff:200.1.2.3", true},
		{models.AccessSite, "200.1.2.4", false},
		{models.AccessSite, "201.5.6.0", true},
		{models.AccessStream, "201.5.6.255", true},
		{models.AccessSite, "201.5.7.0", false},
		{models.AccessStream, "177.0.0.9", false},
		{models.AccessStream, "177.0.0.10", true},
		{models.AccessStream, "177.0.0.20", true},
		{models.AccessStream, "177.0.0.21", false},
		{models.AccessSite, "2804:14c:0:ffff::1", true},
		{models.AccessSite, "2804:14d::1", false},
		{models.AccessSite, "81.2.69.160", true}, // Londres, GB-ENG
		{models.AccessStream, "81.2.69.160", false},
		{models.AccessStream, "89.160.20.112", true}, // Suécia
		{models.AccessSite, "127.0.0.1", false},
	} {
		if got := s.Banned(c.kind, ip(c.ip), ""); got != c.want {
			t.Errorf("Banned(%s, %s) = %v", c.kind, c.ip, got)
		}
	}
}

func TestCompileRejects(t *testing.T) {
	for _, b := range []models.AccessBan{
		{Kind: models.BanIP, Value: "abc", Site: true},
		{Kind: models.BanIP, Value: "200.1.2.3"},
		{Kind: models.BanIP, Value: "127.0.0.1", Site: true},
		{Kind: models.BanRange, Value: "0.0.0.0/0", Site: true},
		{Kind: models.BanRange, Value: "::/0", Site: true},
		{Kind: models.BanRange, Value: "1.0.0.0-200.0.0.0", Site: true},
		{Kind: models.BanRange, Value: "10.0.0.9-10.0.0.1", Site: true},
		{Kind: models.BanRange, Value: "10.0.0.1-2804::1", Site: true},
		{Kind: models.BanRange, Value: "10.0.0.1-", Site: true},
		{Kind: models.BanRegion, Value: "Brasil", Site: true},
		{Kind: "x", Value: "1.1.1.1", Site: true},
	} {
		if _, err := compile(b); err == nil {
			t.Errorf("aceitou %+v", b)
		}
	}
}

func TestParseListeners(t *testing.T) {
	const doc = `<?xml version="1.0"?><icestats><source mount="/geral"><Listeners>4</Listeners>
<listener><IP>127.0.0.1</IP><UserAgent>VLC/3 sdm-ip=1.1.1.1 sdm-ip=200.1.2.3</UserAgent><Connected>65</Connected><ID>7</ID></listener>
<listener><IP>127.0.0.1</IP><UserAgent>Lavf/60</UserAgent><Connected>1</Connected><ID>8</ID></listener>
<listener><IP>201.9.9.9</IP><UserAgent>x sdm-ip=1.1.1.1</UserAgent><Connected>1</Connected><ID>9</ID></listener>
<listener><IP>127.0.0.1</IP><UserAgent>sdm-ip=2804::1</UserAgent><Connected>1</Connected><ID>10</ID></listener>
</source></icestats>`
	got, err := parseListeners(strings.NewReader(doc), "geral")
	if err != nil {
		t.Fatal(err)
	}
	want := []listener{
		{"geral", "7", ip("200.1.2.3"), "VLC/3 sdm-ip=1.1.1.1", 65 * time.Second},
		{"geral", "9", ip("201.9.9.9"), "x sdm-ip=1.1.1.1", time.Second},
		{"geral", "10", ip("2804::1"), "", time.Second},
	}
	if len(got) != len(want) {
		t.Fatalf("got %+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("[%d] = %+v, quero %+v", i, got[i], want[i])
		}
	}
}

func TestGeoUpdate(t *testing.T) {
	data, err := os.ReadFile(testDB)
	if err != nil {
		t.Fatal(err)
	}
	var pkg bytes.Buffer
	gz := gzip.NewWriter(&pkg)
	tw := tar.NewWriter(gz)
	for name, body := range map[string][]byte{"GeoLite2-City_x/LICENSE.txt": []byte("x"), "GeoLite2-City_x/GeoLite2-City.mmdb": data} {
		_ = tw.WriteHeader(&tar.Header{Name: name, Typeflag: tar.TypeReg, Mode: 0o644, Size: int64(len(body))})
		_, _ = tw.Write(body)
	}
	_ = tw.Close()
	_ = gz.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if u, p, _ := r.BasicAuth(); u != "42" || p != "chave" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write(pkg.Bytes())
	}))
	defer srv.Close()

	path := filepath.Join(t.TempDir(), "sub", "city.mmdb")
	bad := NewGeo(path, "42", "errada", slog.Default())
	bad.url = srv.URL
	if err := bad.update(context.Background()); err == nil || bad.Ready() {
		t.Fatal("aceitou credencial inválida")
	}
	g := NewGeo(path, "42", "chave", slog.Default())
	g.url = srv.URL
	for range 2 { // a segunda troca uma base já aberta
		if err := g.update(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if l := g.Lookup(ip("81.2.69.160")); l.CountryCode != "GB" || l.RegionCode != "GB-ENG" || l.City != "Londres" {
		t.Fatalf("Lookup = %+v", l)
	}
	if files, _ := filepath.Glob(filepath.Join(filepath.Dir(path), "*")); len(files) != 1 {
		t.Fatalf("sobrou arquivo temporário: %v", files)
	}
}

func testService(t *testing.T) *Service {
	t.Helper()
	url := os.Getenv("DATABASE_URL")
	if url == "" {
		t.Skip("DATABASE_URL não setada — pulando teste de integração")
	}
	if err := db.Migrate(url); err != nil {
		t.Fatal(err)
	}
	pool, err := db.Open(context.Background(), url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := pool.Exec(context.Background(), `TRUNCATE access_sessions, access_bans`); err != nil {
		t.Fatal(err)
	}
	return New(pool, NewGeo(testDB, "", "", slog.Default()), "", "", slog.Default())
}

func TestSiteSessions(t *testing.T) {
	s := testService(t)
	ctx := context.Background()
	hit := func(visitor string, returned, click bool, addr string) {
		t.Helper()
		if err := s.RecordSite(ctx, SiteHit{VisitorID: visitor, Returned: returned, IP: ip(addr), UserAgent: chromeWin + "\x00\xff", Path: "/", Click: click}); err != nil {
			t.Fatal(err)
		}
	}
	// Primeira visita (sem cookie) + heartbeat + clique = uma sessão.
	hit("a", false, true, "81.2.69.160")
	hit("a", true, false, "81.2.69.160")
	hit("a", true, true, "81.2.69.160")
	// Outro visitante no mesmo IP e navegador (CGNAT).
	hit("b", false, true, "81.2.69.160")
	hit("b", true, false, "81.2.69.160")
	// Robô: um cookie novo por requisição, uma sessão só.
	hit("r1", false, true, "89.160.20.112")
	hit("r2", false, true, "89.160.20.112")

	list, total, _, err := s.Sessions(ctx, models.AccessSite, true, "", 1, 10)
	if err != nil || total != 3 || len(list) != 3 {
		t.Fatalf("total=%d list=%+v err=%v", total, list, err)
	}
	bot, a := list[0], list[2]
	if bot.Hits != 2 || a.Hits != 2 || a.RegionCode != "GB-ENG" || a.Browser != "Chrome 143" || !a.Online {
		t.Fatalf("bot=%+v a=%+v", bot, a)
	}
	// Página além do fim volta para a última; busca literal (sem curinga).
	if list, _, page, _ := s.Sessions(ctx, models.AccessSite, false, "", 99, 2); page != 2 || len(list) != 1 {
		t.Fatalf("page=%d len=%d", page, len(list))
	}
	if _, total, _, _ := s.Sessions(ctx, models.AccessSite, false, "londres", 1, 10); total != 2 {
		t.Fatalf("busca londres = %d", total)
	}
	if _, total, _, _ := s.Sessions(ctx, models.AccessSite, false, "%_%", 1, 10); total != 0 {
		t.Fatalf("busca com curinga = %d", total)
	}
}

func TestSiteNicks(t *testing.T) {
	s := testService(t)
	ctx := context.Background()
	hit := func(h SiteHit) {
		t.Helper()
		h.VisitorID, h.Returned, h.IP, h.UserAgent = "a", true, ip("81.2.69.160"), chromeWin
		if err := s.RecordSite(ctx, h); err != nil {
			t.Fatal(err)
		}
	}
	hit(SiteHit{Path: "/pedidos", Click: true})
	for _, n := range []string{"{sdm_1}", "Zeca", "{sdm_1}"} {
		hit(SiteHit{Nick: n})
	}
	hit(SiteHit{Path: "/pedidos"}) // heartbeat não apaga o apelido
	list, total, _, err := s.Sessions(ctx, models.AccessSite, false, "sdm_1", 1, 10)
	if err != nil || total != 1 || list[0].Target != "/pedidos" || list[0].Hits != 1 || !slices.Equal(list[0].Nicks, []string{"Zeca", "{sdm_1}"}) {
		t.Fatalf("total=%d list=%+v err=%v", total, list, err)
	}

	// Outra sessão do mesmo visitante herda os apelidos; a lista tem limite.
	if _, err := s.pool.Exec(ctx, `UPDATE access_sessions SET last_seen_at = now() - interval '1 hour'`); err != nil {
		t.Fatal(err)
	}
	hit(SiteHit{Path: "/", Click: true})
	for i := range maxNicks - 1 {
		hit(SiteHit{Nick: fmt.Sprintf("n%d", i)})
	}
	list, total, _, err = s.Sessions(ctx, models.AccessSite, false, "", 1, 10)
	if err != nil || total != 2 || len(list[0].Nicks) != maxNicks || list[0].Nicks[0] != "{sdm_1}" || list[0].Nicks[maxNicks-1] != "n8" {
		t.Fatalf("total=%d list=%+v err=%v", total, list, err)
	}
}

func TestStreamSessionsAndBans(t *testing.T) {
	s := testService(t)
	ctx := context.Background()
	rec := func(id, addr string, connected time.Duration) {
		t.Helper()
		if err := s.recordStream(ctx, []listener{{"geral", id, ip(addr), "VLC/3.0", connected}}); err != nil {
			t.Fatal(err)
		}
	}
	rec("1", "81.2.69.160", time.Hour)
	rec("1", "81.2.69.160", time.Hour+time.Second)
	rec("1", "81.2.69.160", time.Second) // Icecast reiniciou e reusou o id
	if _, total, _, err := s.Sessions(ctx, models.AccessStream, false, "", 1, 10); err != nil || total != 2 {
		t.Fatalf("total=%d err=%v", total, err)
	}

	if err := s.AddBan(ctx, models.AccessBan{Kind: models.BanRegion, Value: "GB-ENG", Stream: true}); err != nil {
		t.Fatal(err)
	}
	if err := s.AddBan(ctx, models.AccessBan{Kind: models.BanRegion, Value: "gb-eng", Site: true}); err != nil {
		t.Fatal(err)
	}
	bans, err := s.Bans(ctx)
	if err != nil || len(bans) != 1 || !bans[0].Site || !bans[0].Stream || bans[0].Label != "Inglaterra, Reino Unido" {
		t.Fatalf("bans=%+v err=%v", bans, err)
	}
	if !s.Banned(models.AccessStream, ip("81.2.69.160"), "") {
		t.Fatal("ban não entrou em vigor")
	}
	if err := s.RemoveBan(ctx, bans[0].ID); err != nil {
		t.Fatal(err)
	}
	if s.Banned(models.AccessStream, ip("81.2.69.160"), "") {
		t.Fatal("ban não foi removido")
	}
}
