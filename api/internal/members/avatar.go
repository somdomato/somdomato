package members

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/color"
	_ "image/gif" // registra o decoder
	"image/jpeg"
	_ "image/png" // idem
	"os"
	"path/filepath"
	"sync"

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
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > maxAvatarPixels/cfg.Height {
		return nil, ErrBadImage
	}
	decodeMu.Lock()
	defer decodeMu.Unlock()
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
