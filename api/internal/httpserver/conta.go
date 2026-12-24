package httpserver

import (
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/somdomato/somdomato/api/internal/auth"
	"github.com/somdomato/somdomato/api/internal/ergo"
	"github.com/somdomato/somdomato/api/internal/members"
	"github.com/somdomato/somdomato/api/internal/settings"
	"github.com/somdomato/somdomato/api/internal/sse"
	"github.com/somdomato/somdomato/api/models"
	"github.com/somdomato/somdomato/api/rbac"
	"github.com/somdomato/somdomato/web/templates/components"
	"github.com/somdomato/somdomato/web/templates/pages"
)

// Conta: o login do site É a conta do chat, e o mesmo login abre o painel para
// quem tem papel. Senha e cadastro ficam no Ergo (internal/ergo); o site guarda
// a sessão num cookie (middleware.go) e o avatar em internal/members, e entrega ao webchat um token para ele entrar sozinho
// na mesma conta (GET /conta/chat-token).

const (
	minMemberPassword = 8
	maxMemberPassword = 200
)

// memberNick é mais restrito que o IRC: sem os símbolos []{}\|^, que ninguém
// espera num cadastro. Contas antigas do chat com eles entram normalmente.
var memberNick = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]{1,19}$`)

// reservedNickPrefixes são os apelidos gerados para visitantes sem conta.
var reservedNickPrefixes = []string{"sdm_", "guest"}

var (
	memberRegisterLimiter = newIPRateLimiter(5, time.Hour)
	memberAvatarLimiter   = newIPRateLimiter(10, 10*time.Minute)
)

func registerContaRoutes(mux *http.ServeMux, app *App) {
	mux.HandleFunc("GET /avatar/{nick}", handleAvatar(app))
	mux.HandleFunc("GET /avatar-eventos", handleAvatarEvents(app))
	if app.Ergo == nil {
		// O cabeçalho pede o botão em toda página: vazio = sem botão.
		mux.HandleFunc("GET /conta/botao", func(w http.ResponseWriter, _ *http.Request) { setHTMLHeaders(w) })
		return
	}
	mux.HandleFunc("GET /conta", handleConta(app))
	mux.HandleFunc("GET /conta/modal", handleContaModal(app))
	mux.HandleFunc("GET /conta/botao", handleContaButton(app))
	mux.HandleFunc("GET /conta/chat-token", handleChatToken(app))
	mux.HandleFunc("POST /conta/entrar", requireCSRF(handleContaLogin(app)))
	mux.HandleFunc("POST /conta/cadastrar", requireCSRF(handleContaRegister(app)))
	mux.HandleFunc("POST /conta/ligar", requireCSRF(handleContaLink(app)))
	mux.HandleFunc("POST /conta/sair", requireCSRF(handleContaLogout(app)))
	mux.HandleFunc("POST /conta/avatar", limitBody(members.MaxAvatarBytes+64<<10, requireCSRF(handleContaAvatar(app))))
	mux.HandleFunc("POST /conta/avatar/remover", requireCSRF(handleContaAvatarRemove(app)))
}

func avatarURL(app *App, r *http.Request, account string) (src string, custom bool) {
	file, err := app.Members.Avatar(r.Context(), account)
	if err != nil {
		app.Log.Error("buscando avatar", "error", err)
	}
	src = "/avatar/" + url.PathEscape(account)
	if file != "" {
		src += "?v=" + strings.TrimSuffix(file, ".jpg")
	}
	return src, file != ""
}

func contaPanel(w http.ResponseWriter, r *http.Request, app *App, s *session) components.ContaPanelData {
	d := components.ContaPanelData{CSRFToken: ensureCSRFCookie(w, r), Account: s.account()}
	switch {
	case d.Account != "":
		d.AvatarURL, d.HasAvatar = avatarURL(app, r, d.Account)
	case s != nil:
		// Só tem e-mail: o painel oferece ligar a conta do chat, com o apelido
		// que estava logado antes da sessão única, se houver.
		d.Unlinked = s.user.Name
		d.Nick = sessionFromCookie(app, r, legacySessionCookieName).account()
	}
	if s.isAdmin() {
		d.Role = rbac.RoleLabels[rbac.Role(s.user.Role)]
	}
	return d
}

// renderConta responde só o painel ao htmx (modal ou página) e a página
// inteira a um formulário comum.
func renderConta(w http.ResponseWriter, r *http.Request, app *App, d components.ContaPanelData) {
	if r.Header.Get("HX-Request") == "true" && r.Header.Get("HX-Boosted") != "true" {
		render(w, components.ContaPanel(d))
		return
	}
	player := buildPlayerData(r.Context(), app, genreFromQuery(r))
	render(w, pages.Conta(pages.ContaData{Player: player, IsAdmin: isAdminRequest(app, r), Panel: d}))
}

// accountChanged avisa a página (static/js/conta.js): o cabeçalho se atualiza
// e, se a conta mudou, o chat reconecta nela.
func accountChanged(w http.ResponseWriter, reconnectChat bool) {
	setHXTriggers(w, map[string]any{"sdmConta": map[string]any{"chat": reconnectChat}})
}

func handleConta(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		trackPageView(app, w, r, r.URL.Path)
		renderConta(w, r, app, contaPanel(w, r, app, currentSession(app, r)))
	}
}

func handleContaModal(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if redirectNonHTMXModal(w, r, "/conta") {
			return
		}
		render(w, components.ContaPanel(contaPanel(w, r, app, currentSession(app, r))))
	}
}

func handleContaButton(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s := currentSession(app, r)
		if s == nil {
			render(w, components.ContaButton("", "", false))
			return
		}
		s.renew(w, r, app)
		name, src := s.account(), ""
		if name != "" {
			src, _ = avatarURL(app, r, name)
		} else {
			name = s.user.Name
		}
		render(w, components.ContaButton(name, src, s.isAdmin()))
	}
}

func handleContaLogin(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		nick, password := strings.TrimSpace(r.PostFormValue("nick")), r.PostFormValue("password")
		fail := func(msg string) {
			d := contaPanel(w, r, app, nil)
			d.Nick, d.Error = nick, msg
			renderConta(w, r, app, d)
		}
		if !loginLimiter.Allow(realIP(r).String()) {
			fail("Muitas tentativas. Tente de novo em alguns minutos.")
			return
		}
		user, err := authenticate(app, r, nick, password)
		if err != nil && !errors.Is(err, auth.ErrInvalidCredentials) {
			app.Log.Error("entrando na conta", "error", err)
			fail("Não deu para conferir a senha agora. Tente de novo em instantes.")
			return
		}
		if err != nil || (user.Account == "" && !rbac.IsAdminRole(user.Role)) {
			recordPanelLogin(app, r, nick, models.LoginFailed)
			fail("Apelido ou senha incorretos.")
			return
		}
		recordPanelLogin(app, r, nick, models.LoginOK)
		if err := openSession(w, r, app, user, nick, true); err != nil {
			app.Log.Error("iniciando sessão da conta", "error", err)
			http.Error(w, "erro interno", http.StatusInternalServerError)
			return
		}
		showSession(w, r, app, user, "")
	}
}

// recordPanelLogin leva ao histórico do painel só os logins de quem tem papel.
func recordPanelLogin(app *App, r *http.Request, login string, result models.LoginResult) {
	ok, err := app.Auth.IsPanelLogin(r.Context(), login)
	if err != nil {
		app.Log.Error("histórico de logins", "error", err)
	}
	if ok {
		recordLogin(app, r, login, result)
	}
}

// handleContaLink liga a conta do chat a quem entrou com e-mail. A senha do chat
// prova que ela é da mesma pessoa.
func handleContaLink(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		nick, password := strings.TrimSpace(r.PostFormValue("nick")), r.PostFormValue("password")
		s := currentSession(app, r)
		fail := func(msg string) {
			d := contaPanel(w, r, app, s)
			d.Nick, d.Error = nick, msg
			renderConta(w, r, app, d)
		}
		switch {
		case s == nil:
			fail("Sua sessão expirou. Entre de novo.")
			return
		case s.account() != "":
			fail("Você já tem uma conta do chat ligada.")
			return
		case !loginLimiter.Allow(realIP(r).String()):
			fail("Muitas tentativas. Tente de novo em alguns minutos.")
			return
		case strings.Contains(nick, "@"):
			fail("Use o apelido do chat, não o e-mail.")
			return
		}
		chat, err := authenticate(app, r, nick, password)
		if errors.Is(err, auth.ErrInvalidCredentials) {
			fail("Apelido ou senha do chat incorretos.")
			return
		}
		if err == nil {
			err = app.Auth.LinkAccount(r.Context(), s.user.ID, chat.Account)
		}
		if errors.Is(err, auth.ErrAccountLinked) {
			fail("Essa conta do chat já está ligada a outra pessoa.")
			return
		}
		if err != nil {
			app.Log.Error("ligando conta do chat", "error", err)
			fail("Não deu para ligar a conta agora. Tente de novo em instantes.")
			return
		}
		app.Log.Info("conta do chat ligada", "account", chat.Account, "user", s.user.ID)
		s.user.Account = chat.Account
		setCookie(w, app, legacySessionCookieName, "", -1)
		showSession(w, r, app, s.user, "Pronto! Agora é uma conta só: "+chat.Account+".")
	}
}

func handleContaRegister(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		nick, password := strings.TrimSpace(r.PostFormValue("nick")), r.PostFormValue("password")
		fail := func(msg string) {
			d := contaPanel(w, r, app, nil)
			d.Register, d.Nick, d.Error = true, nick, msg
			renderConta(w, r, app, d)
		}
		if msg := validateRegistration(nick, password, r.PostFormValue("confirm")); msg != "" {
			fail(msg)
			return
		}
		if !memberRegisterLimiter.Allow(realIP(r).String()) {
			fail("Muitos cadastros seguidos. Tente de novo mais tarde.")
			return
		}
		switch err := app.Ergo.Register(r.Context(), nick, password); {
		case errors.Is(err, ergo.ErrAccountExists):
			fail("Esse apelido já tem dono. Se for você, use Entrar.")
		case errors.Is(err, ergo.ErrBadPassphrase):
			fail("Essa senha não é aceita pelo chat. Escolha outra.")
		case err != nil:
			app.Log.Error("cadastrando conta", "error", err)
			fail("Não deu para criar a conta agora. Tente de novo em instantes.")
		default:
			if err := startAccountSession(w, r, app, nick, true); err != nil {
				app.Log.Error("iniciando sessão da conta", "error", err)
				http.Error(w, "erro interno", http.StatusInternalServerError)
				return
			}
			showSession(w, r, app, &models.User{Name: nick, Account: nick, Role: string(rbac.RoleUser)}, "Conta criada! Ela já vale no chat.")
		}
	}
}

func validateRegistration(nick, password, confirm string) string {
	if !memberNick.MatchString(nick) {
		return "O apelido precisa ter de 2 a 20 caracteres, começar com letra e usar só letras sem acento, números, _ ou -."
	}
	for _, p := range reservedNickPrefixes {
		if strings.HasPrefix(strings.ToLower(nick), p) {
			return "Esse apelido é reservado para visitantes. Escolha outro."
		}
	}
	if utf8.RuneCountInString(password) < minMemberPassword {
		return fmt.Sprintf("A senha precisa ter pelo menos %d caracteres.", minMemberPassword)
	}
	if len(password) > maxMemberPassword || !utf8.ValidString(password) || strings.ContainsFunc(password, unicode.IsControl) {
		return "Essa senha é longa demais ou tem caracteres inválidos."
	}
	if password != confirm {
		return "As duas senhas não são iguais."
	}
	return ""
}

// showSession mostra o painel da conta de quem acabou de entrar: o cookie novo
// ainda não está no pedido.
func showSession(w http.ResponseWriter, r *http.Request, app *App, user *models.User, notice string) {
	accountChanged(w, true)
	d := contaPanel(w, r, app, &session{claims: &auth.Claims{}, user: user})
	d.Notice = notice
	renderConta(w, r, app, d)
}

func handleContaLogout(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		endSession(w, app)
		// A sessão é a mesma do painel: quem sai de dentro dele não pode ficar lá.
		if u, err := url.Parse(r.Header.Get("HX-Current-URL")); err == nil && strings.HasPrefix(u.Path, "/admin") {
			w.Header().Set("HX-Redirect", "/")
			return
		}
		accountChanged(w, true)
		renderConta(w, r, app, contaPanel(w, r, app, nil))
	}
}

func handleContaAvatar(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s := currentSession(app, r)
		account := s.account()
		fail := func(msg string) {
			d := contaPanel(w, r, app, s)
			d.Error = msg
			renderConta(w, r, app, d)
		}
		if account == "" {
			fail("Sua sessão expirou. Entre de novo.")
			return
		}
		if !memberAvatarLimiter.Allow(realIP(r).String()) {
			fail("Muitas trocas seguidas. Tente de novo em alguns minutos.")
			return
		}
		f, _, err := r.FormFile("avatar")
		if err != nil {
			fail("Escolha uma imagem.")
			return
		}
		defer f.Close()
		data, err := io.ReadAll(f)
		if err != nil {
			fail("Não deu para ler a imagem. Tente de novo.")
			return
		}
		file, err := members.SaveAvatar(app.Cfg.CoversDir, data)
		if errors.Is(err, members.ErrBadImage) {
			fail("Use uma imagem JPEG, PNG, WebP, GIF ou SVG de até 10 MB.")
			return
		}
		if err == nil {
			err = replaceAvatar(app, r, account, file)
		}
		if err != nil {
			app.Log.Error("salvando avatar", "error", err)
			fail("Não deu para salvar a imagem. Tente de novo.")
			return
		}
		accountChanged(w, false)
		d := contaPanel(w, r, app, s)
		d.Notice = "Avatar atualizado."
		renderConta(w, r, app, d)
	}
}

func handleContaAvatarRemove(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s := currentSession(app, r)
		if account := s.account(); account != "" {
			if err := replaceAvatar(app, r, account, ""); err != nil {
				app.Log.Error("removendo avatar", "error", err)
			}
			accountChanged(w, false)
		}
		renderConta(w, r, app, contaPanel(w, r, app, s))
	}
}

// replaceAvatar grava o novo avatar no banco e apaga do disco o que sobrou.
func replaceAvatar(app *App, r *http.Request, account, file string) error {
	old, err := app.Members.SetAvatar(r.Context(), account, file)
	if err != nil {
		members.RemoveAvatar(app.Cfg.CoversDir, file)
		return err
	}
	members.RemoveAvatar(app.Cfg.CoversDir, old)
	app.notifyAvatar(account)
	return nil
}

// notifyAvatar avisa os webchats abertos que o avatar da conta mudou; "" = o
// padrão, que vale para todos que não têm um.
func (app *App) notifyAvatar(account string) {
	app.AvatarHub.Broadcast(sse.Event{Name: "avatar", Data: map[string]string{"nick": members.Key(account)}})
}

// handleAvatarEvents é o stream que o webchat (outro subdomínio) escuta para
// buscar de novo um avatar trocado, sem recarregar a página.
func handleAvatarEvents(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Vary", "Origin")
		if origin := r.Header.Get("Origin"); chatOriginAllowed(origin, app.Cfg.IsProduction()) {
			w.Header().Set("Access-Control-Allow-Origin", origin)
		}
		app.AvatarHub.ServeHTTP(w, r)
	}
}

// serveAvatarFile serve um arquivo de avatar; false se ele não existir. O ETag
// identifica o arquivo: a mesma URL pode voltar a uma imagem mais antiga (quem
// remove o avatar volta ao padrão), e só pela data o navegador ficaria com a nova.
func serveAvatarFile(w http.ResponseWriter, r *http.Request, app *App, file string) bool {
	path := members.AvatarPath(app.Cfg.CoversDir, file)
	if file == "" || !fileExistsOnDisk(path) {
		return false
	}
	w.Header().Set("ETag", `"`+file+`"`)
	http.ServeFile(w, r, path)
	return true
}

// handleAvatar serve o avatar de um apelido do chat. Quem não tem um recebe o
// padrão definido no painel ou, sem ele, um SVG com a inicial: assim os
// webchats usam a URL sem consultar nada antes.
func handleAvatar(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		nick := r.PathValue("nick")
		if nick == "" || len(nick) > 64 || !utf8.ValidString(nick) || strings.ContainsRune(nick, 0) {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		// O navegador guarda a imagem, mas confere o ETag a cada uso: com um
		// prazo, o chat aberto logo após a troca ainda mostraria a antiga.
		w.Header().Set("Cache-Control", "no-cache")
		file, err := app.Members.Avatar(r.Context(), nick)
		if err != nil {
			app.Log.Error("buscando avatar", "error", err)
		}
		if serveAvatarFile(w, r, app, file) {
			return
		}
		def, err := app.Settings.GetDefaultAvatar(r.Context())
		if err != nil {
			app.Log.Error("buscando avatar padrão", "error", err)
		}
		if serveAvatarFile(w, r, app, def) {
			return
		}
		w.Header().Set("Content-Type", "image/svg+xml")
		_, _ = io.WriteString(w, initialAvatar(nick))
	}
}

func initialAvatar(nick string) string {
	h := fnv.New32a()
	_, _ = io.WriteString(h, members.Key(nick))
	initial, _ := utf8.DecodeRuneInString(nick)
	return fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64"><rect width="64" height="64" fill="hsl(%d 45%% 38%%)"/>`+
		`<text x="32" y="33" fill="#fff" font-family="system-ui,sans-serif" font-size="32" font-weight="600" text-anchor="middle" dominant-baseline="central">%s</text></svg>`,
		h.Sum32()%360, html.EscapeString(string(unicode.ToUpper(initial))))
}

// chatOriginAllowed diz se a origem é um dos nossos webchats. Fora de produção
// vale qualquer porta de localhost (stack Podman do repositório chat).
func chatOriginAllowed(origin string, production bool) bool {
	if origin == "https://chat.somdomato.com" || slices.ContainsFunc(settings.ChatClients, func(c settings.ChatClientInfo) bool {
		return strings.TrimSuffix(c.URL, "/") == origin
	}) {
		return true
	}
	u, err := url.Parse(origin)
	return !production && err == nil && u.Scheme == "http" && u.Hostname() == "localhost"
}

// handleChatToken é chamado pelo webchat (outro subdomínio, com o cookie da
// sessão) antes de conectar ao IRC. 204 = visitante, o chat entra sem conta.
func handleChatToken(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Cache-Control", "no-store")
		h.Set("Vary", "Origin")
		origin := r.Header.Get("Origin")
		if !chatOriginAllowed(origin, app.Cfg.IsProduction()) {
			http.Error(w, "origem não permitida", http.StatusForbidden)
			return
		}
		h.Set("Access-Control-Allow-Origin", origin)
		h.Set("Access-Control-Allow-Credentials", "true")

		s := currentSession(app, r)
		account := s.account()
		if account == "" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		// O Ergo não confere suspensão ao aceitar o token; conta suspensa ou
		// apagada também perde a sessão do site.
		name, err := app.Ergo.Lookup(r.Context(), account)
		if err != nil {
			app.Log.Error("emitindo token do chat", "error", err)
			http.Error(w, "chat indisponível", http.StatusBadGateway)
			return
		}
		if name == "" {
			// Quem entrou com e-mail segue no painel, só fica sem o chat.
			if s.claims.Account() != "" {
				endSession(w, app)
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
		token, err := app.Ergo.ChatToken(name)
		if err != nil {
			app.Log.Error("emitindo token do chat", "error", err)
			http.Error(w, "erro interno", http.StatusInternalServerError)
			return
		}
		h.Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"account": name, "token": token})
	}
}
