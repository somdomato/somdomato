package uploads

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"

	"github.com/dhowden/tag"
	"github.com/somdomato/somdomato/api/internal/audiofile"
	"github.com/somdomato/somdomato/api/slug"
)

// MaxFileSeconds é a duração máxima de um arquivo enviado pelo painel —
// mesmo limite dos downloads do Deezer (deezerdl.MaxDurationSeconds).
const MaxFileSeconds = 10 * 60

var (
	ErrNotAudio    = errors.New("arquivo não é MP3 nem OGG válido")
	ErrTooLong     = errors.New("faixa longa demais")
	ErrMissingMeta = errors.New("título/artista não identificados")
	ErrDuplicate   = errors.New("música já está na rádio")
)

// ingestSlot limita a uma conversão por vez, para não disputar CPU com o
// Liquidsoap na mesma VPS.
var ingestSlot = make(chan struct{}, 1)

// FileInput é um arquivo enviado pelo painel. Title/Artist vazios são
// preenchidos pelas tags e, na falta delas, pelo nome do arquivo.
type FileInput struct {
	Filename    string
	Title       string
	Artist      string
	Genre       string // categoria escolhida; vazia = automática
	RequestedIP string
	Src         io.Reader
}

// CreateFromFile normaliza o arquivo para o padrão da rádio (ver
// audiofile.Normalize), salva em dir e o coloca na fila de avaliação.
func (s *Store) CreateFromFile(ctx context.Context, tr *audiofile.Transcoder, dir string, in FileInput) error {
	created, err := prepareFile(ctx, tr, dir, in, func(title, artist string) (bool, error) {
		return s.ExistsInRadio(ctx, "", title, artist)
	})
	if err != nil {
		return err
	}
	if _, err := s.Create(ctx, *created); err != nil {
		os.Remove(created.Path)
		return err
	}
	return nil
}

func prepareFile(ctx context.Context, tr *audiofile.Transcoder, dir string, in FileInput, exists func(title, artist string) (bool, error)) (*CreateInput, error) {
	format, ok := uploadFormat(in.Filename)
	if !ok {
		return nil, ErrNotAudio
	}
	br := bufio.NewReader(in.Src)
	if head, _ := br.Peek(4); !audiofile.MatchesSignature(format, head) {
		return nil, ErrNotAudio
	}

	select {
	case ingestSlot <- struct{}{}:
		defer func() { <-ingestSlot }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}

	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("criando diretório de uploads: %w", err)
	}
	// Os temporários ficam no diretório final para o rename ser atômico;
	// ".part" os esconde do seed.
	raw, err := os.CreateTemp(dir, "*.src.part")
	if err != nil {
		return nil, fmt.Errorf("criando temporário: %w", err)
	}
	defer os.Remove(raw.Name())
	_, copyErr := io.Copy(raw, br)
	if err := errors.Join(copyErr, raw.Close()); err != nil {
		return nil, fmt.Errorf("gravando temporário: %w", err)
	}

	title, artist, cover, coverMIME := readMeta(raw.Name(), in)
	if title == "" || artist == "" {
		return nil, ErrMissingMeta
	}
	if dup, err := exists(title, artist); err != nil {
		return nil, err
	} else if dup {
		return nil, ErrDuplicate
	}

	out, err := os.CreateTemp(dir, "*.ogg.part")
	if err != nil {
		return nil, fmt.Errorf("criando temporário: %w", err)
	}
	out.Close()
	defer os.Remove(out.Name()) // sem efeito após o rename

	seconds, err := tr.Normalize(ctx, raw.Name(), format, out.Name(), MaxFileSeconds)
	if err != nil {
		if errors.Is(err, audiofile.ErrInvalidAudio) {
			return nil, fmt.Errorf("%w: %v", ErrNotAudio, err)
		}
		return nil, fmt.Errorf("normalizando áudio: %w", err)
	}
	if seconds > MaxFileSeconds {
		return nil, ErrTooLong
	}

	cover, coverMIME = tr.ShrinkCover(ctx, cover, coverMIME)

	path, err := reservePath(dir, title, artist)
	if err != nil {
		return nil, err
	}
	if err := finishFile(out.Name(), path, audiofile.Tags{
		Title: title, Artist: artist, Cover: cover, CoverMIME: coverMIME,
	}); err != nil {
		os.Remove(path)
		return nil, err
	}
	return &CreateInput{
		Title: title, Artist: artist, Filename: filepath.Base(path), Path: path,
		Duration: int(math.Round(seconds)), RequestedIP: in.RequestedIP, Genre: in.Genre,
	}, nil
}

// finishFile move o temporário para path e grava as tags (só depois do
// rename: WriteTags escolhe o formato pela extensão).
func finishFile(tmp, path string, tags audiofile.Tags) error {
	if err := os.Rename(tmp, path); err != nil {
		return fmt.Errorf("movendo arquivo: %w", err)
	}
	if err := audiofile.WriteTags(path, tags); err != nil {
		return err
	}
	// CreateTemp usa 0600; o Liquidsoap roda com outro usuário.
	if err := os.Chmod(path, 0o644); err != nil {
		return fmt.Errorf("ajustando permissão: %w", err)
	}
	return nil
}

// uploadFormat é audiofile.FormatOf aceitando também .oga (o mesmo Ogg; o
// arquivo salvo é sempre .ogg).
func uploadFormat(name string) (audiofile.Format, bool) {
	if strings.EqualFold(filepath.Ext(name), ".oga") {
		return audiofile.FormatOGG, true
	}
	return audiofile.FormatOf(name)
}

// readMeta resolve título/artista (formulário > tags > nome do arquivo
// "Artista - Título") e a capa embutida.
func readMeta(path string, in FileInput) (title, artist string, cover []byte, coverMIME string) {
	title, artist = cleanText(in.Title), cleanText(in.Artist)
	if f, err := os.Open(path); err == nil {
		defer f.Close()
		if meta, err := tag.ReadFrom(f); err == nil {
			if title == "" {
				title = cleanText(meta.Title())
			}
			if artist == "" {
				artist = cleanText(meta.Artist())
			}
			if pic := meta.Picture(); pic != nil {
				cover, coverMIME = pic.Data, pic.MIMEType
			}
		}
	}

	name := filepath.Base(in.Filename)
	name = strings.TrimSuffix(name, filepath.Ext(name))
	fileArtist, fileTitle, ok := strings.Cut(name, " - ")
	if !ok {
		fileArtist, fileTitle = "", name
	}
	if title == "" {
		title = cleanText(fileTitle)
	}
	if artist == "" {
		artist = cleanText(fileArtist)
	}
	return title, artist, cover, coverMIME
}

// cleanText junta espaços e descarta bytes que o Postgres recusaria (tags
// malformadas podem trazer NUL ou UTF-8 inválido).
func cleanText(s string) string {
	s = strings.ReplaceAll(strings.ToValidUTF8(s, ""), "\x00", "")
	return strings.Join(strings.Fields(s), " ")
}

// reservePath cria (vazio) um arquivo de nome seguro e ainda não usado.
func reservePath(dir, title, artist string) (string, error) {
	base := strings.Trim(slug.Make(artist)+"-"+slug.Make(title), "-")
	if len(base) > 150 {
		base = base[:150]
	}
	if base == "" {
		base = "envio"
	}
	for i := 1; i < 1000; i++ {
		name := base
		if i > 1 {
			name = fmt.Sprintf("%s-%d", base, i)
		}
		path := filepath.Join(dir, name+audiofile.FormatOGG.Ext())
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if err == nil {
			return path, f.Close()
		}
		if !errors.Is(err, os.ErrExist) {
			return "", fmt.Errorf("criando arquivo: %w", err)
		}
	}
	return "", errors.New("nome de arquivo indisponível")
}
