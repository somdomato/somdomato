package deezerdl

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"time"
)

type media struct {
	Errors []mediaError `json:"errors"`
	Data   []struct {
		Media []struct {
			Format  string `json:"format"`
			Sources []struct {
				URL string `json:"url"`
			} `json:"sources"`
		}
		Errors []mediaError `json:"errors"`
	} `json:"data"`
}

type mediaError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (m *media) url() string    { return m.Data[0].Media[0].Sources[0].URL }
func (m *media) format() string { return m.Data[0].Media[0].Format }

// qualityFormats replica os fallbacks do godeez: cada qualidade pedida tem
// uma cadeia de formatos alternativos, então pedir mp3_320 numa conta sem
// premium não falha — o Deezer simplesmente devolve mp3_128, e o chamador
// compara media.format() com o que pediu para saber se houve downgrade.
var qualityFormats = map[string]string{
	"mp3_128": `[{"cipher":"BF_CBC_STRIPE","format":"MP3_128"}]`,
	"mp3_320": `[{"cipher":"BF_CBC_STRIPE","format":"MP3_320"},{"cipher":"BF_CBC_STRIPE","format":"MP3_128"}]`,
}

// fetchMedia resolve a URL de stream para track na qualidade pedida.
func fetchMedia(ctx context.Context, sess *session, track *Track, quality string) (*media, error) {
	formats, ok := qualityFormats[quality]
	if !ok {
		return nil, fmt.Errorf("deezerdl: qualidade desconhecida: %s", quality)
	}

	reqBody := fmt.Sprintf(`{"license_token":"%s","media":[{"type":"FULL","formats":%s}],"track_tokens":["%s"]}`, sess.licenseToken, formats, track.TrackToken)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://media.deezer.com/v1/get_url", bytes.NewBufferString(reqBody))
	if err != nil {
		return nil, err
	}

	resp, err := sess.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusBadRequest {
		return nil, fmt.Errorf("deezerdl: status inesperado ao resolver mídia: %d", resp.StatusCode)
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}

	var m media
	if err := json.Unmarshal(body, &m); err != nil {
		return nil, err
	}

	if len(m.Errors) > 0 {
		return nil, errors.New(m.Errors[0].Message)
	}
	if len(m.Data) > 0 && len(m.Data[0].Errors) > 0 {
		return nil, errors.New(m.Data[0].Errors[0].Message)
	}
	if len(m.Data) == 0 || len(m.Data[0].Media) == 0 || len(m.Data[0].Media[0].Sources) == 0 {
		return nil, errors.New("deezerdl: nenhuma fonte de áudio disponível")
	}

	return &m, nil
}

// streamStatusError é a recusa do CDN de áudio ao abrir o stream.
type streamStatusError struct{ code int }

func (e *streamStatusError) Error() string {
	return fmt.Sprintf("deezerdl: status inesperado no stream: %d", e.code)
}

// streamRetryDelays são as esperas entre tentativas de abrir o stream: o CDN
// de áudio devolve 403 de forma intermitente.
var streamRetryDelays = []time.Duration{time.Second, 3 * time.Second}

// openStream resolve a mídia e abre o stream, tentando de novo em status
// transitórios (ver isTransientStatus). Cada tentativa chama resolve outra
// vez, porque a URL é assinada e a recusada pode continuar recusada.
func openStream(ctx context.Context, sess *session, resolve func() (*media, error)) (io.ReadCloser, int64, error) {
	for attempt := 0; ; attempt++ {
		m, err := resolve()
		if err != nil {
			return nil, 0, fmt.Errorf("resolvendo mídia: %w", err)
		}
		stream, total, err := mediaStream(ctx, sess, m)
		if err == nil {
			return stream, total, nil
		}
		var status *streamStatusError
		if !errors.As(err, &status) || !isTransientStatus(status.code) || attempt >= len(streamRetryDelays) {
			return nil, 0, fmt.Errorf("abrindo stream: %w", err)
		}
		select {
		case <-ctx.Done():
			return nil, 0, ctx.Err()
		case <-time.After(streamRetryDelays[attempt]):
		}
	}
}

// mediaStream abre o stream de áudio. O timeout curto da sessão (pensado
// para chamadas de API rápidas) é removido para esta requisição — um
// download real pode levar bem mais que os 20s do client de sessão; o
// cancelamento fica por conta do ctx (dlCtx com timeout em download.go).
func mediaStream(ctx context.Context, sess *session, m *media) (io.ReadCloser, int64, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, m.url(), nil)
	if err != nil {
		return nil, 0, err
	}

	streamingClient := *sess.httpClient
	streamingClient.Timeout = 0

	resp, err := streamingClient.Do(req)
	if err != nil {
		// TODO(debug): remover após diagnosticar o 403 em prod.
		slog.Error("deezerdl: falha ao conectar no stream", "url_host", redactedHost(m.url()), "error", err)
		return nil, 0, err
	}
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		resp.Body.Close()
		// TODO(debug): remover após diagnosticar o 403 em prod.
		slog.Error("deezerdl: status inesperado no stream",
			"status", resp.StatusCode,
			"url_host", redactedHost(m.url()),
			"format", m.format(),
			"response_headers", resp.Header,
			"response_body", string(body),
		)
		return nil, 0, &streamStatusError{resp.StatusCode}
	}

	return resp.Body, resp.ContentLength, nil
}

// redactedHost devolve só esquema+host+path da URL de stream, sem os
// parâmetros de query (que carregam tokens sensíveis) — seguro para log.
func redactedHost(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return "url inválida"
	}
	u.RawQuery = ""
	return u.String()
}
