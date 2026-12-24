// Package ergo fala com a API HTTP do servidor IRC do chat (repositório
// somdomato/chat). As contas dos ouvintes são as contas NickServ do Ergo: o
// site não guarda senha, só confere e cadastra por aqui.
package ergo

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

var (
	ErrAccountExists = errors.New("conta já existe")
	ErrBadPassphrase = errors.New("senha recusada pelo servidor de chat")
)

// chatTokenTTL só precisa cobrir a conexão ao IRC; a folga é para diferença
// de relógio entre as duas VPS.
const chatTokenTTL = 5 * time.Minute

type Client struct {
	baseURL   string
	apiToken  string
	jwtSecret string
	http      *http.Client
}

// New devolve nil se faltar alguma configuração: sem ela as contas ficam
// desligadas e o resto do site funciona.
func New(baseURL, apiToken, jwtSecret string) *Client {
	if baseURL == "" || apiToken == "" || jwtSecret == "" {
		return nil
	}
	return &Client{
		baseURL: strings.TrimRight(baseURL, "/"), apiToken: apiToken, jwtSecret: jwtSecret,
		http: &http.Client{Timeout: 8 * time.Second},
	}
}

type response struct {
	Success     bool   `json:"success"`
	AccountName string `json:"accountName"`
	Error       string `json:"error"`
	ErrorCode   string `json:"errorCode"`
}

func (c *Client) call(ctx context.Context, endpoint string, params map[string]string) (*response, error) {
	body, err := json.Marshal(params)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/v1/"+endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.apiToken)
	req.Header.Set("Content-Type", "application/json")
	res, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("chamando o Ergo (%s): %w", endpoint, err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Ergo respondeu %d em %s", res.StatusCode, endpoint)
	}
	var out response
	if err := json.NewDecoder(io.LimitReader(res.Body, 64<<10)).Decode(&out); err != nil {
		return nil, fmt.Errorf("lendo resposta do Ergo (%s): %w", endpoint, err)
	}
	return &out, nil
}

// CheckAuth confere a senha. name é o nome da conta como foi cadastrado, ou
// vazio se a conta ou a senha não valem.
func (c *Client) CheckAuth(ctx context.Context, account, password string) (name string, err error) {
	res, err := c.call(ctx, "check_auth", map[string]string{"accountName": account, "passphrase": password})
	if err != nil {
		return "", err
	}
	if res.Error != "" {
		return "", fmt.Errorf("conferindo senha no Ergo: %s", res.Error)
	}
	if !res.Success {
		return "", nil
	}
	return res.AccountName, nil
}

// Register cria a conta no Ergo, já verificada.
func (c *Client) Register(ctx context.Context, account, password string) error {
	res, err := c.call(ctx, "saregister", map[string]string{"accountName": account, "passphrase": password})
	if err != nil {
		return err
	}
	switch {
	case res.Success:
		return nil
	case res.ErrorCode == "ACCOUNT_EXISTS":
		return ErrAccountExists
	case res.ErrorCode == "INVALID_PASSPHRASE":
		return ErrBadPassphrase
	}
	return fmt.Errorf("cadastrando no Ergo: %s", res.Error)
}

// Lookup devolve o nome da conta como foi cadastrado, ou vazio se ela não
// existe ou está suspensa.
func (c *Client) Lookup(ctx context.Context, account string) (name string, err error) {
	res, err := c.call(ctx, "account_details", map[string]string{"accountName": account})
	if err != nil {
		return "", err
	}
	if res.ErrorCode != "" {
		return "", fmt.Errorf("consultando conta no Ergo: %s", res.Error)
	}
	if !res.Success {
		return "", nil
	}
	return res.AccountName, nil
}

// ChatToken emite o token com que o webchat entra na conta (SASL IRCV3BEARER,
// ver accounts.jwt-auth no Ergo). O Ergo aceita o token sem olhar suspensão:
// confira Lookup antes.
func (c *Client) ChatToken(account string) (string, error) {
	return jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
		"preferred_username": account,
		"exp":                time.Now().Add(chatTokenTTL).Unix(),
	}).SignedString([]byte(c.jwtSecret))
}
