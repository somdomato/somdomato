package deezerdl

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"

	"github.com/somdomato/somdomato/api/internal/audiofile"
)

// MaxDurationSeconds rejeita faixas longas antes de gastar banda/CPU
// baixando-as — mesmo limite do sistema antigo (Next.js).
const MaxDurationSeconds = 10 * 60

// DefaultQuality pede mp3_320 mas nunca falha numa conta sem premium: o
// Deezer aplica o fallback (ver qualityFormats) e devolve mp3_128 sozinho.
const DefaultQuality = "mp3_320"

// chunkSize é a largura do stripe que o cipher BF_CBC_STRIPE do Deezer usa.
// Fixo pelo protocolo, não ajustável.
const chunkSize = 2048

var ErrTooLong = fmt.Errorf("faixa maior que %d minutos", MaxDurationSeconds/60)

type Result struct {
	Path     string
	Filename string
	Title    string
	Artist   string
	Duration int
}

// ProgressFunc é chamada conforme os bytes do stream chegam — percent é
// calculado a partir do Content-Length da resposta, nunca de parsing de
// texto. Pode ser chamada com uma frequência alta; o chamador deve
// throttle se for repassar para uma conexão SSE.
type ProgressFunc func(percent int, bytesDone, bytesTotal int64)

// maxNamePart limita cada parte (artista, título) do nome do arquivo, em
// bytes: o filesystem aceita no máximo 255 por nome, e ainda entram o
// separador, a extensão e o sufixo de uniquePath.
const maxNamePart = 110

// sanitize prepara artista/título para uso em nome de arquivo. Preserva
// letras de qualquer alfabeto (com acentos) e a pontuação comum em nomes de
// músicas; "&" vira "e" (como em slug.Make), "/" e similares viram "-" (AC/DC -> AC-DC) e o resto (aspas
// duplas, ":", "#", controles...) vira espaço, pois o caminho passa pelo
// protocolo annotate: do Liquidsoap. NFC garante uma única forma de cada
// letra acentuada.
func sanitize(s string) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case r == utf8.RuneError:
			return ' '
		case unicode.IsLetter(r), unicode.IsMark(r), unicode.IsDigit(r):
			return r
		case strings.ContainsRune("-_'(),.!+", r):
			return r
		case r == '’', r == '‘', r == '`', r == '´':
			return '\''
		case r == '/', r == '\\', r == '|', r == '–', r == '—':
			return '-'
		}
		return ' '
	}, norm.NFC.String(strings.ReplaceAll(s, "&", " e ")))
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > maxNamePart {
		cut := maxNamePart
		for !utf8.RuneStart(s[cut]) {
			cut--
		}
		s = s[:cut]
	}
	// Sem ponto no começo: viraria arquivo oculto.
	return strings.TrimSpace(strings.TrimLeft(s, ". "))
}

// Download busca, decripta e tagueia uma faixa, salvando-a em uploadsDir.
// Bloqueia até haver um slot livre no semáforo global de downloads
// concorrentes (respeitando ctx), então uma rajada de pedidos faz fila em
// vez de abrir N conexões simultâneas contra o Deezer.
//
// O Deezer sempre entrega MP3. Se o client tiver um transcoder OGG (padrão,
// AUDIO_FORMAT=ogg), o MP3 decriptado é convertido para Ogg Vorbis e só o
// .ogg vai para o catálogo. Se a conversão falhar por qualquer motivo que
// não seja cancelamento (ffmpeg quebrado, saída inválida...), o download
// NÃO falha: o MP3 original é mantido e um aviso é logado. A conversão
// roda dentro do slot do semáforo, então no máximo maxConcurrentDownloads
// ffmpegs (de 1 thread cada) rodam ao mesmo tempo.
func (c *Client) Download(ctx context.Context, trackID, uploadsDir string, onProgress ProgressFunc) (*Result, error) {
	if !c.configured() {
		return nil, ErrNotConfigured
	}

	if err := acquireSlot(ctx); err != nil {
		return nil, err
	}
	defer releaseSlot()

	sess, err := getSession(ctx, c.arl, false)
	if err != nil {
		if errors.Is(err, errInvalidARL) {
			return nil, err
		}
		return nil, fmt.Errorf("autenticando no Deezer: %w", err)
	}

	track, err := fetchTrack(ctx, sess, trackID)
	if err != nil {
		// A sessão pode ter expirado (não é só ARL inválido de cara — o
		// cookie jar pode ter perdido validade com o tempo); uma única
		// tentativa de reautenticação cobre esse caso sem mascarar erros
		// reais (ID inexistente etc, que voltam a falhar do mesmo jeito).
		sess, rerr := getSession(ctx, c.arl, true)
		if rerr != nil {
			return nil, fmt.Errorf("buscando faixa: %w", err)
		}
		track, err = fetchTrack(ctx, sess, trackID)
		if err != nil {
			return nil, fmt.Errorf("buscando faixa: %w", err)
		}
	}

	if d, err := strconv.Atoi(track.Duration); err == nil && d > MaxDurationSeconds {
		return nil, ErrTooLong
	}

	if err := os.MkdirAll(uploadsDir, 0o755); err != nil {
		return nil, fmt.Errorf("criando diretório de uploads: %w", err)
	}

	stream, total, err := openStream(ctx, sess, func() (*media, error) {
		return fetchMedia(ctx, sess, track, DefaultQuality)
	})
	if err != nil {
		return nil, err
	}

	key := blowfishKey(track.ID)
	tmpPath, err := streamToTempFile(ctx, stream, uploadsDir, key, total, onProgress)
	if err != nil {
		return nil, fmt.Errorf("baixando áudio: %w", err)
	}

	audioPath, format, err := c.convertIfConfigured(ctx, tmpPath, uploadsDir, trackID)
	if err != nil {
		return nil, err
	}

	title := track.FullTitle()
	artist := track.Artist
	filename := fmt.Sprintf("%s - %s%s", sanitize(artist), sanitize(title), format.Ext())
	outputPath := uniquePath(filepath.Join(uploadsDir, filename))

	if err := os.Rename(audioPath, outputPath); err != nil {
		os.Remove(audioPath)
		return nil, fmt.Errorf("movendo arquivo baixado: %w", err)
	}

	cover, _ := fetchCoverImage(ctx, sess, track) // capa é best-effort
	if err := audiofile.WriteTags(outputPath, audiofile.Tags{
		Title: title, Artist: artist, ISRC: track.ISRC, Cover: cover, CoverMIME: "image/jpeg",
	}); err != nil {
		// Falha ao tagear não invalida o download — o arquivo de áudio já
		// está correto e completo, só sem metadados embutidos.
		slog.Warn("deezerdl: falha ao gravar tags", "path", outputPath, "error", err)
	}

	// os.CreateTemp cria o .part com modo 0600 e o Rename preserva esse
	// modo — o Liquidsoap roda com outro usuário e precisaria de leitura,
	// senão o request falha com "Read permission denied" e a rádio só toca
	// vinhetas. Feito depois do WriteTags porque ele regrava o arquivo.
	if err := os.Chmod(outputPath, 0o644); err != nil {
		return nil, fmt.Errorf("ajustando permissão do arquivo baixado: %w", err)
	}

	duration, _ := strconv.Atoi(track.Duration)
	return &Result{
		Path:     outputPath,
		Filename: filepath.Base(outputPath),
		Title:    title,
		Artist:   artist,
		Duration: duration,
	}, nil
}

// convertIfConfigured converte o MP3 temporário em mp3Path para Ogg Vorbis
// quando o client tem transcoder. Retorna o arquivo temporário que deve
// seguir adiante e seu formato. Em sucesso, o MP3 temporário é apagado; em
// falha de conversão, o MP3 é devolvido intacto (fallback). Só retorna erro
// se ctx foi cancelado/expirou — nesse caso nenhum temporário sobra.
func (c *Client) convertIfConfigured(ctx context.Context, mp3Path, dir, trackID string) (string, audiofile.Format, error) {
	if c.oggTranscoder == nil {
		return mp3Path, audiofile.FormatMP3, nil
	}

	oggFile, err := os.CreateTemp(dir, "*.ogg.part")
	if err != nil {
		slog.Warn("deezerdl: não foi possível criar temporário OGG, mantendo MP3", "track_id", trackID, "error", err)
		return mp3Path, audiofile.FormatMP3, nil
	}
	oggPath := oggFile.Name()
	oggFile.Close()

	if err := c.oggTranscoder.ToOggVorbis(ctx, mp3Path, oggPath); err != nil {
		os.Remove(oggPath)
		if ctxErr := ctx.Err(); ctxErr != nil {
			os.Remove(mp3Path)
			return "", "", fmt.Errorf("convertendo para OGG: %w", ctxErr)
		}
		slog.Warn("deezerdl: conversão para OGG falhou, mantendo MP3", "track_id", trackID, "error", err)
		return mp3Path, audiofile.FormatMP3, nil
	}

	os.Remove(mp3Path)
	return oggPath, audiofile.FormatOGG, nil
}

func uniquePath(path string) string {
	ext := filepath.Ext(path)
	stem := strings.TrimSuffix(path, ext)
	candidate := path
	for i := 2; fileExists(candidate); i++ {
		candidate = fmt.Sprintf("%s (%d)%s", stem, i, ext)
	}
	return candidate
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// streamToTempFile decripta o stream direto para um arquivo .part no
// próprio uploadsDir (garante rename atômico, mesmo filesystem) e nunca
// bufferiza mais que um chunk (2048 bytes) de cada vez — o custo de memória
// por download é constante, não proporcional ao tamanho do arquivo.
func streamToTempFile(ctx context.Context, stream io.ReadCloser, dir string, key []byte, total int64, onProgress ProgressFunc) (string, error) {
	defer stream.Close()

	file, err := os.CreateTemp(dir, "*.part")
	if err != nil {
		return "", err
	}
	tmpPath := file.Name()
	done := false
	defer func() {
		if !done {
			file.Close()
			os.Remove(tmpPath)
		}
	}()

	buffer := make([]byte, chunkSize)
	var written int64
	lastReported := -1
	lastReportAt := time.Now()

	for chunk := 0; ; chunk++ {
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		default:
		}

		totalRead := 0
		for totalRead < chunkSize {
			n, err := stream.Read(buffer[totalRead:])
			totalRead += n
			if err != nil {
				if errors.Is(err, io.EOF) {
					break
				}
				return "", err
			}
		}
		if totalRead == 0 {
			break
		}

		out := buffer[:totalRead]
		if chunk%3 == 0 && totalRead == chunkSize {
			out, err = decryptBlowfishChunk(buffer[:totalRead], key)
			if err != nil {
				return "", err
			}
		}

		if _, err = file.Write(out); err != nil {
			return "", err
		}
		written += int64(totalRead)

		// Throttle: no máximo ~4 eventos de progresso por segundo por
		// download, e só quando o percentual muda — evita floodar a
		// goroutine (e a conexão SSE) do lado do handler HTTP quando há
		// dezenas de downloads simultâneos.
		if onProgress != nil && total > 0 {
			percent := int(written * 100 / total)
			if percent != lastReported && time.Since(lastReportAt) > 250*time.Millisecond {
				onProgress(percent, written, total)
				lastReported = percent
				lastReportAt = time.Now()
			}
		}

		if totalRead < chunkSize {
			break
		}
	}

	if err := file.Sync(); err != nil {
		return "", err
	}
	if err := file.Close(); err != nil {
		return "", err
	}
	done = true

	if onProgress != nil {
		onProgress(100, written, total)
	}
	return tmpPath, nil
}
