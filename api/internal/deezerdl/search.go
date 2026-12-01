package deezerdl

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// searchHTTPClient é dedicado à busca pública (api.deezer.com/search), que
// não exige autenticação — nunca reaproveita o client de sessão (com
// cookies) nem bloqueia no mutex de login.
var searchHTTPClient = &http.Client{Timeout: 8 * time.Second}

type SearchResult struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Artist    string `json:"artist"`
	Thumbnail string `json:"thumbnail"`
	Duration  int    `json:"duration"`
	// AlbumID serve só para consultar o gênero (Deezer não expõe gênero na
	// faixa); não vai para o cliente.
	AlbumID  int64 `json:"-"`
	ArtistID int64 `json:"-"`
}

// MaxSearchLimit é o maior "limit" que a busca pública do Deezer aceita.
const MaxSearchLimit = 100

// SearchPage é uma página da busca pública do Deezer.
//
// Atenção: o Deezer pagina sobre o catálogo global e só depois remove as
// faixas indisponíveis na região de quem consulta. Uma página pode vir com
// bem menos itens que o "limit" (às vezes nenhum) e ainda assim haver mais
// resultados adiante — por isso a continuação vem de NextIndex/HasMore
// (campo "next" da resposta), nunca de len(Results).
type SearchPage struct {
	Results   []SearchResult
	NextIndex int  // "index" da próxima página
	HasMore   bool // o Deezer informou uma próxima página
	Total     int  // total aproximado informado pelo Deezer
}

// Search consulta a busca pública do Deezer — sem custo de autenticação,
// então não passa pelo semáforo de downloads nem pela sessão cacheada.
// offset é o índice do primeiro resultado (paginação via parâmetro "index"
// da API do Deezer).
func Search(ctx context.Context, query string, limit, offset int) (SearchPage, error) {
	if limit <= 0 || limit > MaxSearchLimit {
		limit = 25
	}
	if offset < 0 {
		offset = 0
	}

	u := url.URL{Scheme: "https", Host: "api.deezer.com", Path: "/search"}
	q := u.Query()
	q.Set("q", query)
	q.Set("limit", fmt.Sprintf("%d", limit))
	q.Set("index", fmt.Sprintf("%d", offset))
	u.RawQuery = q.Encode()

	resp, err := doPublicGet(ctx, u.String())
	if err != nil {
		return SearchPage{}, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return SearchPage{}, fmt.Errorf("deezerdl: busca falhou com status %d", resp.StatusCode)
	}

	var data struct {
		Data []struct {
			ID       int    `json:"id"`
			Title    string `json:"title"`
			Duration int    `json:"duration"`
			Artist   struct {
				ID   int64  `json:"id"`
				Name string `json:"name"`
			} `json:"artist"`
			Album struct {
				ID          int64  `json:"id"`
				CoverMedium string `json:"cover_medium"`
				CoverSmall  string `json:"cover_small"`
			} `json:"album"`
		} `json:"data"`
		Total int             `json:"total"`
		Next  string          `json:"next"`
		Error json.RawMessage `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&data); err != nil {
		return SearchPage{}, err
	}
	if len(data.Error) > 0 && string(data.Error) != "null" {
		return SearchPage{}, fmt.Errorf("deezerdl: erro da API do Deezer: %s", data.Error)
	}

	results := make([]SearchResult, 0, len(data.Data))
	for _, item := range data.Data {
		thumb := item.Album.CoverMedium
		if thumb == "" {
			thumb = item.Album.CoverSmall
		}
		results = append(results, SearchResult{
			ID:        fmt.Sprintf("%d", item.ID),
			Title:     item.Title,
			Artist:    item.Artist.Name,
			Thumbnail: thumb,
			Duration:  item.Duration,
			AlbumID:   item.Album.ID,
			ArtistID:  item.Artist.ID,
		})
	}

	page := SearchPage{Results: results, NextIndex: offset + limit, Total: data.Total}
	if data.Next != "" {
		page.HasMore = true
		if n, ok := nextIndex(data.Next); ok && n > offset {
			page.NextIndex = n
		}
	} else if data.Total > offset+limit {
		// Sem "next" mas o total diz que há mais: confia no total.
		page.HasMore = true
	}
	return page, nil
}

// nextIndex extrai o parâmetro "index" da URL "next" devolvida pelo Deezer.
func nextIndex(next string) (int, bool) {
	u, err := url.Parse(next)
	if err != nil {
		return 0, false
	}
	n, err := strconv.Atoi(u.Query().Get("index"))
	if err != nil || n < 0 {
		return 0, false
	}
	return n, true
}
