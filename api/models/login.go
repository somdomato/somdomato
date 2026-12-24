package models

import "time"

// LoginResult é o desfecho de uma tentativa de login (admin_logs.action).
type LoginResult string

const (
	LoginOK     LoginResult = "login_ok"
	LoginFailed LoginResult = "login_failed" // e-mail ou senha inválidos
	LoginDenied LoginResult = "login_denied" // senha certa, papel sem painel
)

// AdminLogin é uma linha do histórico de logins do painel.
type AdminLogin struct {
	Result    LoginResult
	At        time.Time
	IP        string
	Name      string // vazio se o e-mail não é de ninguém
	Email     string
	UserAgent string
	Browser   string
	OS        string
	Place     string
}
