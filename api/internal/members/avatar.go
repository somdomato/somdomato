package members

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"image"
	"image/color"
	_ "image/gif" // registra o decoder
	"image/jpeg"
	_ "image/png" // idem
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp" // idem

	"github.com/somdomato/somdomato/api/internal/banners"
)

const (
	// MaxAvatarBytes limita o arquivo enviado.
	MaxAvatarBytes = 10 << 20
	// maxAvatarPixels barra imagens que caberiam no limite acima, mas
	// ocupariam centenas de MB ao decodificar.
	maxAvatarPixels = 25_000_000
	avatarSize      = 256
	// svgSize é o lado maior do SVG desenhado; a folga é para os que não são
	// quadrados, dos quais só o centro é usado.
	svgSize    = 1024
	svgTimeout = 10 * time.Second
)

// ErrBadImage: o arquivo não é uma imagem aceita.
var ErrBadImage = errors.New("imagem inválida ou grande demais")

// decodeMu: uma foto decodificada ocupa até ~200 MB; uma por vez basta.
var decodeMu sync.Mutex

func avatarDir(coversDir string) string { return filepath.Join(coversDir, "avatares") }

// AvatarPath é o caminho em disco de um avatar gravado por SaveAvatar.
func AvatarPath(coversDir, file string) string {
	return filepath.Join(avatarDir(coversDir), filepath.Base(file))
}

// SaveAvatar recorta a imagem num quadrado de 256px e a grava como JPEG. Por
// ser sempre recodificada, o arquivo servido não leva nada do original
// (localização no EXIF, conteúdo escondido).
func SaveAvatar(coversDir string, data []byte) (string, error) {
	out, err := encodeAvatar(data)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(avatarDir(coversDir), 0o755); err != nil {
		return "", fmt.Errorf("criando pasta de avatares: %w", err)
	}
	var id [12]byte
	_, _ = rand.Read(id[:])
	file := hex.EncodeToString(id[:]) + ".jpg"
	if err := os.WriteFile(AvatarPath(coversDir, file), out, 0o644); err != nil {
		return "", fmt.Errorf("gravando avatar: %w", err)
	}
	return file, nil
}

func RemoveAvatar(coversDir, file string) {
	if file != "" {
		_ = os.Remove(AvatarPath(coversDir, file))
	}
}

func encodeAvatar(data []byte) ([]byte, error) {
	if len(data) > MaxAvatarBytes {
		return nil, ErrBadImage
	}
	decodeMu.Lock()
	defer decodeMu.Unlock()
	if isSVG(data) {
		var err error
		if data, err = renderSVG(data); err != nil {
			return nil, err
		}
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > maxAvatarPixels/cfg.Height {
		return nil, ErrBadImage
	}
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, ErrBadImage
	}

	b := src.Bounds()
	side := min(b.Dx(), b.Dy())
	if side == 0 {
		return nil, ErrBadImage
	}
	x, y := b.Min.X+(b.Dx()-side)/2, b.Min.Y+(b.Dy()-side)/2
	dst := image.NewRGBA(image.Rect(0, 0, avatarSize, avatarSize))
	// JPEG não tem transparência: o fundo é o do site.
	draw.Draw(dst, dst.Bounds(), image.NewUniform(color.RGBA{0x17, 0x17, 0x17, 0xff}), image.Point{}, draw.Src)
	draw.CatmullRom.Scale(dst, dst.Bounds(), src, image.Rect(x, y, x+side, y+side), draw.Over, nil)

	var out bytes.Buffer
	if err := jpeg.Encode(&out, orient(dst, banners.JPEGOrientation(data)), &jpeg.Options{Quality: 88}); err != nil {
		return nil, fmt.Errorf("codificando avatar: %w", err)
	}
	return out.Bytes(), nil
}

// isSVG diz se o primeiro elemento do arquivo é <svg>.
func isSVG(data []byte) bool {
	d := xml.NewDecoder(bytes.NewReader(data))
	d.Strict = false
	d.CharsetReader = func(_ string, r io.Reader) (io.Reader, error) { return r, nil }
	for {
		tok, err := d.RawToken()
		if err != nil {
			return false
		}
		if el, ok := tok.(xml.StartElement); ok {
			return el.Name.Local == "svg"
		}
	}
}

// renderSVG desenha o SVG em PNG com o rsvg-convert (pacote librsvg2-bin). O
// SVG nunca é servido: ele pode ter scripts, que rodariam no domínio do site.
// Lido da entrada padrão, também não consegue abrir arquivos do servidor.
func renderSVG(data []byte) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), svgTimeout)
	defer cancel()
	size := strconv.Itoa(svgSize)
	cmd := exec.CommandContext(ctx, "rsvg-convert", "--format", "png", "--width", size, "--height", size, "--keep-aspect-ratio")
	cmd.Stdin = bytes.NewReader(data)
	out, err := cmd.Output()
	if errors.Is(err, exec.ErrNotFound) {
		return nil, fmt.Errorf("convertendo SVG: %w", err)
	}
	if err != nil {
		return nil, ErrBadImage // SVG inválido ou pesado demais
	}
	return out, nil
}

// orient aplica a tag Orientation do EXIF (fotos de celular vêm deitadas) a
// uma imagem quadrada.
func orient(src *image.RGBA, o int) *image.RGBA {
	if o < 2 || o > 8 {
		return src
	}
	n := src.Bounds().Dx() - 1
	dst := image.NewRGBA(src.Bounds())
	for y := 0; y <= n; y++ {
		for x := 0; x <= n; x++ {
			sx, sy := x, y
			switch o {
			case 2:
				sx = n - x
			case 3:
				sx, sy = n-x, n-y
			case 4:
				sy = n - y
			case 5:
				sx, sy = y, x
			case 6:
				sx, sy = y, n-x
			case 7:
				sx, sy = n-y, n-x
			case 8:
				sx, sy = n-y, x
			}
			dst.SetRGBA(x, y, src.RGBAAt(sx, sy))
		}
	}
	return dst
}
