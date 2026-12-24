package auth

import (
	"testing"
	"time"

	"github.com/somdomato/somdomato/api/models"
)

func TestSessionToken(t *testing.T) {
	u := &models.User{ID: 7, Role: "admin", PasswordHash: "hash-1"}
	for _, remember := range []bool{false, true} {
		token, err := IssueToken("segredo", u, remember)
		if err != nil {
			t.Fatal(err)
		}
		c, err := ParseToken("segredo", token)
		if err != nil {
			t.Fatal(err)
		}
		if got := c.ExpiresAt.Sub(c.IssuedAt.Time); got != TTL(remember) {
			t.Errorf("remember=%v: validade %s, quero %s", remember, got, TTL(remember))
		}
		if !c.ValidFor("segredo", u) {
			t.Error("token recém-emitido deveria valer")
		}
		if c.ValidFor("segredo", &models.User{ID: 7, PasswordHash: "hash-2"}) {
			t.Error("trocar a senha deveria invalidar o token")
		}
		if c.ValidFor("segredo", nil) {
			t.Error("usuário removido deveria invalidar o token")
		}
		if c.NeedsRenewal(time.Now()) {
			t.Error("token novo não deveria ser renovado")
		}
		if got := c.NeedsRenewal(time.Now().Add(25 * time.Hour)); got != remember {
			t.Errorf("remember=%v: renovação após 25h = %v", remember, got)
		}
	}
}
