// Package autodownload mantém a rádio recebendo música nova mesmo sem
// envios de usuários: quando ninguém baixou nada em /enviar durante o
// cooldown configurado e já passou o intervalo desde o último download
// automático (ambos padrão 8h, ajustáveis em /admin/envios), o servidor
// escolhe sozinho uma faixa sertaneja que ainda não existe na rádio, baixa
// do Deezer e a coloca na mesma fila de avaliação por IA dos envios comuns
// — marcada com uploads.auto = true.
//
// Regras (todas obrigatórias):
//  1. a faixa precisa ser sertaneja — o álbum tem que estar classificado
//     como Sertanejo no Deezer (deezerdl.AlbumIsSertanejoStrict, sem o
//     fail-open da busca pública);
//  2. a faixa não pode existir na rádio (uploads.Store.ExistsInRadio);
//  3. nenhum usuário pode ter enviado música nas últimas N horas (cooldown);
//  4. nenhum download automático nas últimas M horas (intervalo) — o
//     automático roda no máximo uma vez por intervalo.
package autodownload

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"sync"
	"time"

	"github.com/somdomato/somdomato/api/internal/deezerdl"
	"github.com/somdomato/somdomato/api/internal/settings"
	"github.com/somdomato/somdomato/api/internal/uploads"
)

const (
	// tickInterval é de quanto em quanto tempo as condições são checadas —
	// a granularidade do cooldown na prática.
	tickInterval = 10 * time.Minute
	// firstTickDelay dá tempo do resto do servidor subir antes da primeira
	// checagem.
	firstTickDelay = time.Minute
	// failureBackoff evita martelar o Deezer quando uma rodada falha
	// (sem candidata, download quebrado, API fora do ar).
	failureBackoff = time.Hour

	// Limites de quantas consultas uma rodada pode fazer à API pública.
	maxArtistsPerRun     = 15
	maxAlbumChecksPerRun = 40
	topTracksPerArtist   = 50
	// maxMissesPerArtist: a lista de artistas do gênero Sertanejo no Deezer
	// mistura pagode, funk, forró etc. Se os primeiros álbuns consultados de
	// um artista não são sertanejos, ele é descartado — senão um único
	// artista de outro gênero (50 faixas em dezenas de álbuns) esgota o
	// limite de consultas da rodada.
	maxMissesPerArtist = 3

	downloadTimeout = 5 * time.Minute
)

// ErrNoCandidate indica que nenhuma faixa satisfez as regras nesta rodada.
var ErrNoCandidate = errors.New("nenhuma faixa sertaneja inédita encontrada")

type Worker struct {
	deezer     *deezerdl.Client
	uploads    *uploads.Store
	settings   *settings.Store
	uploadsDir string
	log        *slog.Logger

	mu           sync.Mutex // impede duas rodadas simultâneas
	backoffUntil time.Time

	// statusMu protege status separadamente de mu, para que o painel possa
	// lê-lo enquanto uma rodada (que segura mu por minutos) está em curso.
	statusMu sync.Mutex
	status   Status
}

// Status é o resultado da última rodada que de fato tentou baixar algo
// (passou por todas as condições), exibido em /admin/envios. Fica só em
// memória: zera quando o servidor reinicia.
type Status struct {
	// LastAttemptAt é quando a última rodada começou; zero se nenhuma
	// rodada tentou baixar desde que o servidor subiu.
	LastAttemptAt time.Time
	// LastError é o erro da última rodada; vazio se ela deu certo.
	LastError string
	// RetryAt é até quando o worker espera após uma falha; zero se a última
	// rodada deu certo.
	RetryAt time.Time
}

// Status devolve uma cópia do resultado da última rodada. Seguro para
// receptor nil (worker não criado).
func (w *Worker) Status() Status {
	if w == nil {
		return Status{}
	}
	w.statusMu.Lock()
	defer w.statusMu.Unlock()
	return w.status
}

func (w *Worker) setStatus(st Status) {
	w.statusMu.Lock()
	w.status = st
	w.statusMu.Unlock()
}

func New(deezer *deezerdl.Client, uploadsStore *uploads.Store, settingsStore *settings.Store, uploadsDir string, log *slog.Logger) *Worker {
	return &Worker{deezer: deezer, uploads: uploadsStore, settings: settingsStore, uploadsDir: uploadsDir, log: log}
}

// Run bloqueia até ctx ser cancelado; deve rodar em sua própria goroutine.
// Sem cliente Deezer (DEEZER_ARL ausente) não faz nada.
func (w *Worker) Run(ctx context.Context) {
	if w.deezer == nil {
		w.log.Warn("autodownload: DEEZER_ARL não configurado, download automático desligado")
		return
	}

	timer := time.NewTimer(firstTickDelay)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			w.tick(ctx)
			timer.Reset(tickInterval)
		}
	}
}

func (w *Worker) tick(ctx context.Context) {
	if !w.mu.TryLock() {
		return
	}
	defer w.mu.Unlock()

	if time.Now().Before(w.backoffUntil) {
		return
	}

	cfg, err := w.settings.GetAutoDownload(ctx)
	if err != nil {
		w.log.Error("autodownload: lendo configuração", "error", err)
		return
	}
	if !cfg.Enabled {
		return
	}

	next, err := NextAt(ctx, w.uploads, cfg)
	if err != nil {
		w.log.Error("autodownload: consultando últimos envios", "error", err)
		return
	}
	if time.Now().Before(next) {
		return
	}

	started := time.Now()
	if err := w.downloadOne(ctx); err != nil {
		if ctx.Err() != nil {
			return
		}
		w.log.Warn("autodownload: rodada falhou", "error", err, "retry_in", failureBackoff.String())
		w.backoffUntil = time.Now().Add(failureBackoff)
		w.setStatus(Status{LastAttemptAt: started, LastError: err.Error(), RetryAt: w.backoffUntil})
		return
	}
	w.setStatus(Status{LastAttemptAt: started})
}

// NextAt devolve a partir de quando um download automático é permitido: o
// maior entre (último envio de usuário + cooldown) e (último download
// automático + intervalo). Tempo zero significa "já permitido".
func NextAt(ctx context.Context, store *uploads.Store, cfg settings.AutoDownload) (time.Time, error) {
	var next time.Time
	if t, ok, err := store.LastUserCreatedAt(ctx); err != nil {
		return time.Time{}, err
	} else if ok {
		next = t.Add(cfg.Cooldown())
	}
	if t, ok, err := store.LastAutoCreatedAt(ctx); err != nil {
		return time.Time{}, err
	} else if ok {
		if n := t.Add(cfg.Interval()); n.After(next) {
			next = n
		}
	}
	return next, nil
}

func (w *Worker) downloadOne(ctx context.Context) error {
	cand, err := w.pickCandidate(ctx)
	if err != nil {
		return err
	}

	dlCtx, cancel := context.WithTimeout(ctx, downloadTimeout)
	defer cancel()
	result, err := w.deezer.Download(dlCtx, cand.ID, w.uploadsDir, nil)
	if err != nil {
		return err
	}

	id, err := w.uploads.Create(ctx, uploads.CreateInput{
		Title: result.Title, Artist: result.Artist, DeezerID: cand.ID, Thumbnail: cand.Thumbnail,
		Filename: result.Filename, Path: result.Path, Duration: result.Duration, Auto: true,
	})
	if err != nil {
		return err
	}
	w.log.Info("autodownload: faixa baixada automaticamente",
		"upload_id", id, "deezer_id", cand.ID, "title", result.Title, "artist", result.Artist)
	return nil
}

// pickStats conta por que as faixas de uma rodada foram descartadas; vai na
// mensagem de ErrNoCandidate para o painel mostrar onde a rodada travou.
type pickStats struct {
	artists, artistErrors   int
	artistsSkipped          int
	tracks, badDuration     int
	inRadio                 int
	albumChecks, albumNotSj int
	albumErrors             int
	lastAlbumErr            error
	albumCapHit             bool
}

func (st pickStats) err() error {
	msg := fmt.Sprintf("%d artistas (%d com erro, %d descartados por não serem sertanejos), %d faixas: %d já na rádio, %d com duração inválida; %d álbuns consultados: %d não sertanejos, %d com erro",
		st.artists, st.artistErrors, st.artistsSkipped, st.tracks, st.inRadio, st.badDuration, st.albumChecks, st.albumNotSj, st.albumErrors)
	if st.albumCapHit {
		msg += fmt.Sprintf(" (limite de %d consultas atingido)", maxAlbumChecksPerRun)
	}
	if st.lastAlbumErr != nil {
		msg += fmt.Sprintf(" — último erro: %v", st.lastAlbumErr)
	}
	return fmt.Errorf("%w (%s)", ErrNoCandidate, msg)
}

// pickCandidate percorre artistas sertanejos em ordem aleatória e, dentro
// de cada um, suas faixas populares também em ordem aleatória, devolvendo a
// primeira que passa por todas as regras. As checagens baratas (duração,
// banco) vêm antes da consulta de gênero ao Deezer.
func (w *Worker) pickCandidate(ctx context.Context) (*deezerdl.SearchResult, error) {
	artists, err := deezerdl.SertanejoArtists(ctx)
	if err != nil {
		return nil, err
	}
	rand.Shuffle(len(artists), func(i, j int) { artists[i], artists[j] = artists[j], artists[i] })
	if len(artists) > maxArtistsPerRun {
		artists = artists[:maxArtistsPerRun]
	}

	var st pickStats
	st.artists = len(artists)
	albumVerdict := map[int64]bool{}
	for _, a := range artists {
		tracks, err := deezerdl.ArtistTopTracks(ctx, a.ID, topTracksPerArtist)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			st.artistErrors++
			w.log.Warn("autodownload: listando faixas do artista", "artist", a.Name, "error", err)
			continue
		}
		rand.Shuffle(len(tracks), func(i, j int) { tracks[i], tracks[j] = tracks[j], tracks[i] })

		// Álbuns distintos deste artista reprovados como não sertanejos
		// (um aprovado já devolve a faixa, então não há acerto a zerar).
		misses := 0
		for i := range tracks {
			if misses >= maxMissesPerArtist {
				st.artistsSkipped++
				break
			}
			t := &tracks[i]
			st.tracks++
			if t.Duration <= 0 || t.Duration > deezerdl.MaxDurationSeconds {
				st.badDuration++
				continue
			}

			exists, err := w.uploads.ExistsInRadio(ctx, t.ID, t.Title, t.Artist)
			if err != nil {
				return nil, err
			}
			if exists {
				st.inRadio++
				continue
			}

			ok, cached := albumVerdict[t.AlbumID]
			if !cached {
				if st.albumChecks >= maxAlbumChecksPerRun {
					st.albumCapHit = true
					return nil, st.err()
				}
				st.albumChecks++
				ok, err = deezerdl.AlbumIsSertanejoStrict(ctx, t.AlbumID)
				if err != nil {
					if ctx.Err() != nil {
						return nil, ctx.Err()
					}
					st.albumErrors++
					st.lastAlbumErr = err
					continue // não cacheia: falha transitória não prova nada
				}
				albumVerdict[t.AlbumID] = ok
				if !ok {
					st.albumNotSj++
					misses++
				}
			}
			if ok {
				return t, nil
			}
		}
	}
	return nil, st.err()
}
