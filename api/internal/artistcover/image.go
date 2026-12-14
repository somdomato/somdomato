package artistcover

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"unicode"

	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"

	"github.com/somdomato/somdomato/api/slug"
)

// maxImageBytes limita o download da imagem de origem — nenhuma capa de
// artista legítima chega perto disso, é só uma trava contra resposta
// inesperada/maliciosa de uma fonte externa.
const maxImageBytes = 10 << 20 // 10MB

// downloadImage baixa a imagem em url e valida que o Content-Type é mesmo
// uma imagem antes de devolver os bytes.
func downloadImage(ctx context.Context, client *http.Client, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	// Wikimedia rejeita com 403 requisições sem User-Agent identificável
	// (mesma política que já vale pra chamada da API em wikidata.go) — as
	// candidatas do Wikidata carregam bem no navegador do admin (que manda
	// seu próprio User-Agent), mas o download server-side aqui falhava sem
	// isso, mesmo com uma URL válida.
	req.Header.Set("User-Agent", musicbrainzUserAgent)
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("download da capa falhou com status %d", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "" && !strings.HasPrefix(ct, "image/") {
		return nil, fmt.Errorf("resposta não é uma imagem (Content-Type: %s)", ct)
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, maxImageBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) == 0 {
		return nil, fmt.Errorf("download da capa veio vazio")
	}
	if len(data) > maxImageBytes {
		return nil, fmt.Errorf("imagem maior que o limite de %d bytes", maxImageBytes)
	}
	return data, nil
}

// SaveCover recebe os bytes crus de uma imagem (baixada de uma fonte
// externa, ou enviada manualmente pelo admin), converte para webp via
// cwebp e move para [coversDir]/artistas/[slug-do-artista]/[hash].webp —
// retorna a URL pública (/covers/artistas/[slug]/[hash].webp), já que
// coversDir é servido em /covers/ (ver api/internal/httpserver/files.go).
//
// O nome do arquivo é o hash do conteúdo, nunca um nome fixo: cada capa nova
// ganha uma URL nova. Isso evita (1) o navegador reaproveitar a capa antiga
// do cache — a URL muda em todo lugar que a mostra (player, blocos,
// páginas) — e (2) uma busca automática em voo sobrescrever no disco a capa
// que o admin acabou de escolher: cada gravação vai para o seu próprio
// arquivo e só o banco (artist_covers.cover_path) decide qual vale.
//
// cwebpPath é o caminho resolvido do binário cwebp (via exec.LookPath) —
// vazio significa que a conversão não está disponível neste ambiente, e o
// chamador deve tratar isso como "capa indisponível" em vez de propagar erro.
func SaveCover(cwebpPath, artistName string, data []byte, coversDir string) (string, error) {
	if cwebpPath == "" {
		return "", fmt.Errorf("cwebp não está disponível neste ambiente")
	}
	slug := slugify(artistName)
	if slug == "" {
		return "", fmt.Errorf("nome de artista não gera um diretório válido: %q", artistName)
	}

	srcFile, err := os.CreateTemp("", "artist-cover-src-*")
	if err != nil {
		return "", fmt.Errorf("criando arquivo temporário: %w", err)
	}
	srcPath := srcFile.Name()
	defer os.Remove(srcPath)
	if _, err := srcFile.Write(data); err != nil {
		srcFile.Close()
		return "", fmt.Errorf("gravando imagem temporária: %w", err)
	}
	if err := srcFile.Close(); err != nil {
		return "", fmt.Errorf("fechando imagem temporária: %w", err)
	}

	finalDir := filepath.Join(coversDir, "artistas", slug)
	if err := os.MkdirAll(finalDir, 0o755); err != nil {
		return "", fmt.Errorf("criando diretório de capa do artista: %w", err)
	}
	tmpFile, err := os.CreateTemp(finalDir, ".cover-*.tmp")
	if err != nil {
		return "", fmt.Errorf("criando arquivo temporário da capa: %w", err)
	}
	tmpDest := tmpFile.Name()
	tmpFile.Close()
	defer os.Remove(tmpDest)

	// -resize 600 0: limita o lado maior a 600px mantendo a proporção
	// (0 = calcular automaticamente); -q 78: boa qualidade visual sem
	// gerar arquivos grandes — equilíbrio pensado pra não pesar disco/
	// banda da VPS com centenas de capas de artista.
	cmd := exec.Command(cwebpPath, "-quiet", "-q", "78", "-resize", "600", "0", srcPath, "-o", tmpDest)
	if out, err := cmd.CombinedOutput(); err != nil {
		// Já é WebP (ex.: animado, que o cwebp não lê, ou cwebp antigo sem
		// suporte a entrada WebP): grava o arquivo como veio.
		if http.DetectContentType(data) != "image/webp" {
			return "", fmt.Errorf("convertendo capa para webp: %w (%s)", err, strings.TrimSpace(string(out)))
		}
		if werr := os.WriteFile(tmpDest, data, 0o644); werr != nil {
			return "", fmt.Errorf("gravando capa webp: %w", werr)
		}
	}

	converted, err := os.ReadFile(tmpDest)
	if err != nil || len(converted) == 0 {
		return "", fmt.Errorf("lendo capa convertida: %w", err)
	}
	sum := sha256.Sum256(converted)
	name := hex.EncodeToString(sum[:])[:16] + ".webp"
	if err := os.Chmod(tmpDest, 0o644); err != nil {
		return "", fmt.Errorf("ajustando permissão da capa: %w", err)
	}
	if err := os.Rename(tmpDest, filepath.Join(finalDir, name)); err != nil {
		return "", fmt.Errorf("movendo capa para o caminho final: %w", err)
	}

	return "/covers/artistas/" + slug + "/" + name, nil
}

// LocalFile converte uma URL de capa de artista (/covers/artistas/...) no
// caminho do arquivo em disco; ok=false para qualquer outra coisa (capa
// padrão do site, capa de música, URL externa).
func LocalFile(coversDir, coverPath string) (string, bool) {
	rel, ok := strings.CutPrefix(coverPath, "/covers/artistas/")
	if !ok || rel == "" || strings.Contains(rel, "..") {
		return "", false
	}
	return filepath.Join(coversDir, "artistas", filepath.FromSlash(rel)), true
}

// normalizeArtistName remove acentos e baixa a caixa, preservando espaços —
// usado para comparar nomes de artista vindos de fontes externas (que podem
// variar acentuação/caixa) sem virar um slug de diretório.
func normalizeArtistName(name string) string {
	t := transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC)
	ascii, _, err := transform.String(t, name)
	if err != nil {
		ascii = name
	}
	return strings.Join(strings.Fields(strings.ToLower(ascii)), " ")
}

// slugify normaliza o nome do artista para um componente de diretório
// (ver slug.Make).
func slugify(name string) string { return slug.Make(name) }

// Slugify expõe slugify para outros pacotes que precisam de nomes de
// arquivo seguros (ex.: upload de vinhetas).
func Slugify(name string) string { return slugify(name) }
