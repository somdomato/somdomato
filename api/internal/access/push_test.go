package access

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somdomato/somdomato/api/models"
)

func mustRules(t *testing.T, bans ...models.AccessBan) []rule {
	t.Helper()
	var out []rule
	for _, b := range bans {
		r, err := compile(b)
		if err != nil {
			t.Fatalf("%+v: %v", b, err)
		}
		out = append(out, r)
	}
	return out
}

func TestAgentBan(t *testing.T) {
	s := &Service{Geo: &Geo{}}
	rules := mustRules(t, models.AccessBan{Kind: models.BanAgent, Value: "AhrefsBot", Site: true})
	s.rules.Store(&rules)
	const ua = "Mozilla/5.0 (compatible; ahrefsbot/7.0)"
	if !s.Banned(models.AccessSite, ip("200.1.2.3"), ua) {
		t.Error("agente não foi banido")
	}
	if s.Banned(models.AccessStream, ip("200.1.2.3"), ua) || s.Banned(models.AccessSite, ip("200.1.2.3"), chromeWin) ||
		s.Banned(models.AccessSite, ip("127.0.0.1"), ua) {
		t.Error("ban atingiu quem não devia")
	}
	for _, v := range []string{"", "ab", "Mozilla/5.0", "Safari", "chrome/", "a\nb;c", strings.Repeat("x", 513)} {
		if _, err := compile(models.AccessBan{Kind: models.BanAgent, Value: v, Site: true}); err == nil {
			t.Errorf("aceitou %q", v)
		}
	}
	// Um agente completo pode ser banido, mesmo sendo de navegador comum.
	mustRules(t, models.AccessBan{Kind: models.BanAgent, Value: commonAgents[0], Site: true})
}

func TestPrefixes(t *testing.T) {
	for _, c := range []struct{ from, to, want string }{
		{"10.0.0.0", "10.0.0.255", "10.0.0.0/24"},
		{"10.0.0.1", "10.0.0.4", "10.0.0.1/32 10.0.0.2/31 10.0.0.4/32"},
		{"255.255.255.254", "255.255.255.255", "255.255.255.254/31"},
		{"2804::", "2804:0:ffff:ffff:ffff:ffff:ffff:ffff", "2804::/32"},
	} {
		var got []string
		for _, p := range prefixes(ip(c.from), ip(c.to)) {
			got = append(got, p.String())
		}
		if s := strings.Join(got, " "); s != c.want {
			t.Errorf("%s-%s = %s, quero %s", c.from, c.to, s, c.want)
		}
	}
}

func TestCFExpression(t *testing.T) {
	rules := mustRules(t,
		models.AccessBan{Kind: models.BanIP, Value: "200.1.2.3", Site: true, Stream: true},
		models.AccessBan{Kind: models.BanAgent, Value: `Bad"Bot\1`, Site: true},
		models.AccessBan{Kind: models.BanRegion, Value: "BR-SP", Site: true},
		models.AccessBan{Kind: models.BanRegion, Value: "CN", Stream: true},
	)
	got, skipped, overflow := cfExpression(rules, "radio.x")
	want := `not http.cookie contains "sdm_session=" and (ip.src in {200.1.2.3}` +
		` or (http.host ne "radio.x" and (lower(http.user_agent) contains "bad\"bot\\1"))` +
		` or (http.host eq "radio.x" and (ip.src.country in {"CN"})))`
	if got != want || skipped != 1 || overflow != 0 {
		t.Errorf("got %s (%d, %d)\nquero %s", got, skipped, overflow, want)
	}
	if e, _, _ := cfExpression(nil, "radio.x"); e != "" {
		t.Errorf("sem bans: %q", e)
	}
	var many []models.AccessBan
	for range 20 {
		many = append(many, models.AccessBan{Kind: models.BanAgent, Value: strings.Repeat("z", 400), Site: true})
	}
	if e, _, over := cfExpression(mustRules(t, many...), "radio.x"); len(e) > cfMaxExpression || e == "" || over == 0 {
		t.Errorf("len=%d overflow=%d", len(e), over)
	}
}

// A regra do painel é criada, trocada e removida sem tocar nas outras.
func TestCloudflareSync(t *testing.T) {
	var set *cfRuleset
	var calls []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok" {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"success":false,"errors":[{"message":"sem permissão"}]}`))
			return
		}
		path := strings.TrimPrefix(r.URL.Path, "/zones/z/rulesets")
		body, _ := io.ReadAll(r.Body)
		var rl cfRule
		_ = json.Unmarshal(body, &rl)
		if r.Method != http.MethodGet {
			calls = append(calls, r.Method+" "+path)
		}
		switch {
		case r.Method == http.MethodGet && set == nil:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"success":false}`))
			return
		case r.Method == http.MethodPost && path == "":
			set = &cfRuleset{}
			_ = json.Unmarshal(body, set)
			set.ID, set.Rules[0].ID = "s", "r"
			set.Rules = append([]cfRule{{ID: "outra", Ref: "outra", Expression: "x"}}, set.Rules...)
		case r.Method == http.MethodPatch:
			rl.ID = "r"
			set.Rules[1] = rl
		case r.Method == http.MethodDelete:
			set.Rules = set.Rules[:1]
		case r.Method == http.MethodPost:
			rl.ID = "r"
			set.Rules = append(set.Rules, rl)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "result": set})
	}))
	defer srv.Close()
	c := newCloudflare("tok", "z", "radio.x")
	c.base = srv.URL
	a := mustRules(t, models.AccessBan{Kind: models.BanIP, Value: "1.1.1.1", Site: true})
	b := mustRules(t, models.AccessBan{Kind: models.BanIP, Value: "2.2.2.2", Site: true})
	for _, rules := range [][]rule{nil, a, a, b, nil, nil, a} {
		if _, err := c.sync(context.Background(), rules); err != nil {
			t.Fatal(err)
		}
	}
	want := "POST ,PATCH /s/rules/r,DELETE /s/rules/r,POST /s/rules"
	if got := strings.Join(calls, ","); got != want {
		t.Errorf("chamadas = %s, quero %s", got, want)
	}
	c.token = "errado"
	if _, err := c.sync(context.Background(), a); err == nil || !strings.Contains(err.Error(), "sem permissão") {
		t.Errorf("err = %v", err)
	}
}

// Contrato entre a API e o serviço root: um Nginx de mentira aceita ou recusa.
func TestNginxPush(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("sem python3")
	}
	script, _ := filepath.Abs("../../../ansible/usr/local/sbin/somdomato-bans")
	dir := t.TempDir()
	bin, conf := filepath.Join(dir, "bin"), filepath.Join(dir, "bans.conf")
	_ = os.Mkdir(bin, 0o755)
	for _, name := range []string{"nginx", "systemctl"} {
		sh := "#!/bin/sh\necho " + name + " $* >> " + dir + "/log\n[ ! -e " + dir + "/fail-" + name + " ]\n"
		if err := os.WriteFile(filepath.Join(bin, name), []byte(sh), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	p := &pusher{bansFile: filepath.Join(dir, "bans.txt"), statusFile: filepath.Join(dir, "status.json")}
	// No lugar da unit .path: roda o serviço depois que a lista é gravada.
	push := func(data []byte) error {
		_ = os.Remove(p.bansFile)
		done := make(chan error, 1)
		go func() { done <- p.pushNginx(context.Background(), data) }()
		for {
			if _, err := os.Stat(p.bansFile); err == nil {
				break
			}
		}
		cmd := exec.Command("python3", script, p.bansFile, conf, p.statusFile)
		cmd.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"))
		_ = cmd.Run()
		return <-done
	}
	good := renderBans(mustRules(t,
		models.AccessBan{Kind: models.BanRange, Value: "10.0.0.1-10.0.0.2", Site: true, Stream: true},
		models.AccessBan{Kind: models.BanAgent, Value: `Evil" 1; } $x`, Stream: true},
		models.AccessBan{Kind: models.BanRegion, Value: "BR", Site: true},
	))
	if err := push(good); err != nil {
		t.Fatal(err)
	}
	out, _ := os.ReadFile(conf)
	if s := string(out); strings.Count(s, "10.0.0.2/32 1;") != 2 || !strings.Contains(s, `"~*evil\x22\x201\x3b\x20\x7d\x20\x24x" 1;`) {
		t.Fatalf("config:\n%s", s)
	}
	if err := push([]byte("ip site 1.1.1.1; include /etc/passwd\n")); err == nil || strings.Contains(err.Error(), "passwd") {
		t.Fatalf("linha inválida: %v", err)
	}
	_ = os.WriteFile(filepath.Join(dir, "fail-nginx"), nil, 0o644)
	if err := push([]byte("ip site 1.1.1.1/32\n")); err == nil {
		t.Fatal("ignorou a recusa do Nginx")
	}
	if now, _ := os.ReadFile(conf); string(now) != string(out) {
		t.Fatal("configuração anterior não voltou")
	}
}
