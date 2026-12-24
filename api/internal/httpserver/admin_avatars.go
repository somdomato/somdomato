package httpserver

import (
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/somdomato/somdomato/api/config"
	"github.com/somdomato/somdomato/api/internal/members"
	"github.com/somdomato/somdomato/api/rbac"
	admintpl "github.com/somdomato/somdomato/web/templates/pages/admin"
)

const (
	adminAvatarsPath = "/admin/avatares"
	avatarsPerPage   = 48
)

// avatarMessages: o POST redireciona com ?msg=código, para a mensagem não vir
// de texto livre na URL.
var avatarMessages = map[string]struct {
	text  string
	isErr bool
}{
	"salvo":           {"Avatar salvo. No chat, ele aparece em instantes.", false},
	"removido":        {"Avatar removido. No chat, ele some em instantes.", false},
	"padrao":          {"Avatar padrão salvo. No chat, ele aparece em instantes.", false},
	"padrao-removido": {"Avatar padrão removido. Quem não tem avatar volta a aparecer com a inicial do apelido.", false},
	"imagem":          {"Escolha uma imagem JPEG, PNG, WebP, GIF ou SVG de até 10 MB.", true},
	"conta":           {"Esse apelido não está registrado no chat (ou está suspenso).", true},
	"chat":            {"O chat não respondeu, então não deu para conferir o apelido. Tente de novo em instantes.", true},
	"erro":            {"Não foi possível salvar. Tente de novo.", true},
}

func registerAdminAvatarsRoutes(mux *http.ServeMux, app *App) {
	perm := func(h http.HandlerFunc) http.HandlerFunc { return requirePermission(app, rbac.PermUsersManage, h) }
	mux.HandleFunc("GET "+adminAvatarsPath, perm(handleAdminAvatars(app)))
	mux.HandleFunc("POST "+adminAvatarsPath, limitBody(members.MaxAvatarBytes+64<<10, perm(requireCSRF(handleAdminAvatarSave(app)))))
	mux.HandleFunc("POST "+adminAvatarsPath+"/remover", perm(requireCSRF(handleAdminAvatarRemove(app))))
	mux.HandleFunc("GET "+adminAvatarsPath+"/padrao", perm(handleAdminDefaultAvatar(app)))
	mux.HandleFunc("POST "+adminAvatarsPath+"/padrao", limitBody(members.MaxAvatarBytes+64<<10, perm(requireCSRF(handleAdminDefaultAvatarSave(app)))))
	mux.HandleFunc("POST "+adminAvatarsPath+"/padrao/remover", perm(requireCSRF(handleAdminDefaultAvatarRemove(app))))
}

func handleAdminAvatars(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		d := admintpl.AvatarsPage{
			CSRFToken: ensureCSRFCookie(w, r),
			Nick:      q.Get("apelido"),
			Search:    cleanSearch(q.Get("q")),
		}
		if m, ok := avatarMessages[q.Get("msg")]; ok {
			d.Message, d.IsError = m.text, m.isErr
		}
		def, err := app.Settings.GetDefaultAvatar(r.Context())
		if err != nil {
			app.Log.Error("buscando avatar padrão", "error", err)
		} else if def != "" {
			d.DefaultSrc = adminAvatarsPath + "/padrao?v=" + strings.TrimSuffix(def, ".jpg")
		}
		page, _ := strconv.Atoi(q.Get("page"))
		list, total, page, err := app.Members.WithAvatar(r.Context(), d.Search, page, avatarsPerPage)
		if err != nil {
			app.Log.Error("listando avatares", "error", err)
			d.Message, d.IsError = "Não foi possível carregar os avatares.", true
		}
		for _, m := range list {
			d.Items = append(d.Items, admintpl.AvatarItem{
				Name: m.Name, Src: "/avatar/" + url.PathEscape(m.Name) + "?v=" + strings.TrimSuffix(m.Avatar, ".jpg"),
			})
		}
		d.Info = admintpl.StatsPageInfo{Page: page, PerPage: avatarsPerPage, Total: total}
		player := buildPlayerData(r.Context(), app, config.DefaultGenre)
		render(w, admintpl.Avatars(d, &player))
	}
}

// formNick lê o apelido do formulário; "" se não puder ser um nome de conta.
func formNick(r *http.Request) string {
	nick := strings.TrimSpace(r.PostFormValue("nick"))
	if !validAccountName(nick) {
		return ""
	}
	return nick
}

func validAccountName(name string) bool {
	return name != "" && len(name) <= 64 && utf8.ValidString(name) && !strings.ContainsRune(name, 0)
}

// cleanSearch tira de uma busca o que o Postgres recusa.
func cleanSearch(q string) string {
	return strings.ToValidUTF8(strings.ReplaceAll(strings.TrimSpace(q), "\x00", ""), "")
}

func readAvatarUpload(r *http.Request) ([]byte, error) {
	f, _, err := r.FormFile("avatar")
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(f)
}

func handleAdminAvatarSave(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		nick := formNick(r)
		done := func(msg string) {
			to := url.Values{"msg": {msg}}
			if avatarMessages[msg].isErr {
				to.Set("apelido", nick)
			}
			http.Redirect(w, r, adminAvatarsPath+"?"+to.Encode(), http.StatusSeeOther)
		}
		if nick == "" {
			done("conta")
			return
		}
		data, err := readAvatarUpload(r)
		if err != nil {
			done("imagem")
			return
		}
		account, code := lookupAccount(r.Context(), app, nick)
		if code != "" {
			done(code)
			return
		}
		file, err := members.SaveAvatar(app.Cfg.CoversDir, data)
		if errors.Is(err, members.ErrBadImage) {
			done("imagem")
			return
		}
		if err == nil {
			err = replaceAvatar(app, r, account, file)
		}
		if err != nil {
			app.Log.Error("salvando avatar pelo painel", "error", err)
			done("erro")
			return
		}
		app.Log.Info("avatar trocado pelo painel", "account", account, "admin", claimsFromRequest(app, r).UserID)
		done("salvo")
	}
}

// handleAdminAvatarRemove não consulta o Ergo: precisa funcionar também para
// conta suspensa ou apagada.
func handleAdminAvatarRemove(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		msg := "removido"
		if nick := formNick(r); nick == "" {
			msg = "erro"
		} else if err := replaceAvatar(app, r, nick, ""); err != nil {
			app.Log.Error("removendo avatar pelo painel", "error", err)
			msg = "erro"
		} else {
			app.Log.Info("avatar removido pelo painel", "account", nick, "admin", claimsFromRequest(app, r).UserID)
		}
		http.Redirect(w, r, adminAvatarsPath+"?msg="+msg, http.StatusSeeOther)
	}
}

// handleAdminDefaultAvatar mostra o avatar padrão no painel.
func handleAdminDefaultAvatar(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		file, err := app.Settings.GetDefaultAvatar(r.Context())
		if err != nil {
			app.Log.Error("buscando avatar padrão", "error", err)
		}
		if !serveAvatarFile(w, r, app, file) {
			http.NotFound(w, r)
		}
	}
}

// replaceDefaultAvatar grava o novo padrão ("" remove) e apaga do disco o que
// sobrou.
func replaceDefaultAvatar(app *App, r *http.Request, file string) error {
	old, err := app.Settings.GetDefaultAvatar(r.Context())
	if err == nil {
		err = app.Settings.SetDefaultAvatar(r.Context(), file)
	}
	if err != nil {
		members.RemoveAvatar(app.Cfg.CoversDir, file)
		return err
	}
	members.RemoveAvatar(app.Cfg.CoversDir, old)
	app.notifyAvatar("")
	return nil
}

func handleAdminDefaultAvatarSave(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		msg := "padrao"
		data, err := readAvatarUpload(r)
		if err != nil {
			err = members.ErrBadImage
		}
		var file string
		if err == nil {
			file, err = members.SaveAvatar(app.Cfg.CoversDir, data)
		}
		if err == nil {
			err = replaceDefaultAvatar(app, r, file)
		}
		switch {
		case errors.Is(err, members.ErrBadImage):
			msg = "imagem"
		case err != nil:
			app.Log.Error("salvando avatar padrão", "error", err)
			msg = "erro"
		default:
			app.Log.Info("avatar padrão trocado", "admin", claimsFromRequest(app, r).UserID)
		}
		http.Redirect(w, r, adminAvatarsPath+"?msg="+msg, http.StatusSeeOther)
	}
}

func handleAdminDefaultAvatarRemove(app *App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		msg := "padrao-removido"
		if err := replaceDefaultAvatar(app, r, ""); err != nil {
			app.Log.Error("removendo avatar padrão", "error", err)
			msg = "erro"
		} else {
			app.Log.Info("avatar padrão removido", "admin", claimsFromRequest(app, r).UserID)
		}
		http.Redirect(w, r, adminAvatarsPath+"?msg="+msg, http.StatusSeeOther)
	}
}
