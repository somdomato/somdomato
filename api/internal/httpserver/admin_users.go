package httpserver

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/somdomato/somdomato/api/config"
	"github.com/somdomato/somdomato/api/internal/auth"
	"github.com/somdomato/somdomato/api/models"
	"github.com/somdomato/somdomato/api/rbac"
	admintpl "github.com/somdomato/somdomato/web/templates/pages/admin"
)

// Há um cadastro só: a conta do chat, criada no site ou no próprio chat. O papel
// dado em /admin/usuarios decide se ela abre o painel. O e-mail é só do super
// admin inicial, que pode ligar a ele a sua conta do chat (POST /conta/ligar).

const usersPerPage = 50

// authenticate confere o login, o mesmo no site e no painel: com @ é e-mail; sem,
// é apelido do chat (o IRC não aceita @ em apelido). Conta sem papel volta como
// Ouvinte.
func authenticate(app *App, r *http.Request, login, password string) (*models.User, error) {
	if strings.Contains(login, "@") {
		return app.Auth.Authenticate(r.Context(), login, password)
	}
	if app.Ergo == nil || !validAccountName(login) || password == "" || len(password) > 512 {
		return nil, auth.ErrInvalidCredentials
	}
	account, err := app.Ergo.CheckAuth(r.Context(), login, password)
	if err != nil {
		return nil, err
	}
	if account == "" {
		return nil, auth.ErrInvalidCredentials
	}
	user, err := app.Auth.AccountUser(r.Context(), account)
	if err != nil {
		return nil, err
	}
	if user == nil {
		user = &models.User{Name: account, Account: account, Role: string(rbac.RoleUser)}
	}
	// O nome no Ergo, com as maiúsculas do cadastro, é o que o chat espera.
	user.Account = account
	return user, nil
}

// openSession abre a sessão de quem passou por authenticate com esse login.
func openSession(w http.ResponseWriter, r *http.Request, app *App, user *models.User, login string, remember bool) error {
	if strings.Contains(login, "@") {
		return startSession(w, app, user, remember)
	}
	return startAccountSession(w, r, app, user.Account, remember)
}

// chatUserMessages: o POST redireciona com ?msg=código, para a mensagem não
// vir de texto livre na URL.
var chatUserMessages = map[string]struct {
	text   string
	status int
}{
	"ok":      {"Usuário salvo.", http.StatusOK},
	"proprio": {"Você não pode mudar o próprio papel. Peça a outro administrador.", http.StatusBadRequest},
	"acima":   {"Você não pode dar um papel acima do seu, nem mudar quem está acima de você.", http.StatusForbidden},
	"papel":   {"Papel inválido.", http.StatusBadRequest},
	"conta":   {"Esse apelido não está registrado no chat (ou está suspenso).", http.StatusNotFound},
	"chat":    {"O chat não respondeu, então não deu para conferir o apelido. Tente de novo em instantes.", http.StatusBadGateway},
	"erro":    {"Não foi possível salvar. Tente de novo.", http.StatusInternalServerError},
}

func handleAdminUsersList(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		d := admintpl.UsersPage{CSRFToken: ensureCSRFCookie(w, r), Search: cleanSearch(q.Get("q")), Nick: q.Get("apelido"), HasChat: app.Ergo != nil}
		s := currentSession(app, r)
		d.CanLink = d.HasChat && s.account() == ""
		if m, ok := chatUserMessages[q.Get("msg")]; ok {
			d.Message, d.IsError = m.text, m.status != http.StatusOK
		}
		page, _ := strconv.Atoi(q.Get("page"))
		list, total, page, err := app.Auth.People(r.Context(), d.Search, page, usersPerPage)
		if err != nil {
			app.Log.Error("listando usuários", "error", err)
			d.Message, d.IsError = "Não foi possível carregar os usuários.", true
		}
		for _, p := range list {
			item := admintpl.UserItem{ID: p.ID, Name: p.Name, Email: p.Email, Account: p.Account, Role: p.Role, IsSelf: p.ID != 0 && p.ID == s.user.ID}
			if p.Account != "" {
				item.Src = "/avatar/" + url.PathEscape(p.Name) + "?v=" + strings.TrimSuffix(p.Avatar, ".jpg")
			}
			d.Items = append(d.Items, item)
		}
		d.Info = admintpl.StatsPageInfo{Page: page, PerPage: usersPerPage, Total: total}
		player := buildPlayerData(r.Context(), app, config.DefaultGenre)
		render(w, admintpl.UsersList(d, &player))
	}
}

// setChatRole devolve um código de chatUserMessages. Tirar o papel não
// consulta o Ergo; dar exige que a conta exista e não esteja suspensa.
func setChatRole(ctx context.Context, app *App, nick, role string) string {
	target, err := app.Auth.AccountUser(ctx, nick)
	if err != nil {
		app.Log.Error("buscando papel", "error", err)
		return "erro"
	}
	switch {
	case target != nil && target.ID == ctx.Value(claimsCtxKey).(*auth.Claims).UserID:
		return "proprio"
	case !rbac.IsValidRole(role):
		return "papel"
	case !rbac.CanAssign(actorRole(ctx), role), target != nil && !rbac.CanAssign(actorRole(ctx), target.Role):
		return "acima"
	case nick == "":
		return "conta"
	case role == string(rbac.RoleUser):
		if err := app.Auth.RevokeAccountRole(ctx, nick); err != nil {
			app.Log.Error("tirando papel", "error", err)
			return "erro"
		}
		return "ok"
	}
	account, code := lookupAccount(ctx, app, nick)
	if code != "" {
		return code
	}
	if err := app.Auth.SetAccountRole(ctx, account, rbac.Role(role)); err != nil {
		app.Log.Error("gravando papel", "error", err)
		return "erro"
	}
	return "ok"
}

// lookupAccount confere o apelido no Ergo; code é "" ou o código do erro.
func lookupAccount(ctx context.Context, app *App, nick string) (account, code string) {
	if app.Ergo == nil {
		return "", "chat"
	}
	account, err := app.Ergo.Lookup(ctx, nick)
	if err != nil {
		app.Log.Error("conferindo apelido no chat", "error", err)
		return "", "chat"
	}
	if account == "" {
		return "", "conta"
	}
	return account, ""
}

func logChatRole(app *App, r *http.Request, nick, role string) {
	admin := r.Context().Value(claimsCtxKey).(*auth.Claims).UserID
	app.Log.Info("papel de conta do chat alterado", "account", nick, "role", role, "admin", admin)
}

// handleAdminChatUserAdd traz para a lista alguém que ainda não usou o site.
func handleAdminChatUserAdd(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		nick, role := formNick(r), r.PostFormValue("role")
		code := "conta"
		if nick != "" {
			var account string
			if account, code = lookupAccount(r.Context(), app, nick); code == "" {
				code = setChatRole(r.Context(), app, account, role)
				if code == "ok" {
					logChatRole(app, r, account, role)
					if err := app.Members.Touch(r.Context(), account); err != nil {
						app.Log.Error("registrando conta", "error", err)
						code = "erro"
					}
				}
			}
		}
		to := url.Values{"msg": {code}}
		if code != "ok" {
			to.Set("apelido", nick)
		}
		http.Redirect(w, r, "/admin/usuarios?"+to.Encode(), http.StatusSeeOther)
	}
}

// handleAdminChatUserRole atende o seletor de papel de cada linha (htmx, sem
// trocar nada na página: static/js/admin.js mostra o resultado).
func handleAdminChatUserRole(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		nick, role := formNick(r), r.PostFormValue("role")
		if code := setChatRole(r.Context(), app, nick, role); code != "ok" {
			http.Error(w, chatUserMessages[code].text, chatUserMessages[code].status)
			return
		}
		logChatRole(app, r, nick, role)
		w.WriteHeader(http.StatusNoContent)
	}
}
