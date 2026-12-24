package members

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func pngBytes(t *testing.T, img image.Image) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestEncodeAvatar(t *testing.T) {
	// Faixas laterais azuis somem no recorte central.
	src := image.NewRGBA(image.Rect(0, 0, 300, 100))
	for x := range 300 {
		for y := range 100 {
			c := color.RGBA{0, 0, 255, 255}
			if x >= 100 && x < 200 {
				c = color.RGBA{255, 0, 0, 255}
			}
			src.SetRGBA(x, y, c)
		}
	}
	out, err := encodeAvatar(pngBytes(t, src))
	if err != nil {
		t.Fatal(err)
	}
	img, err := jpeg.Decode(bytes.NewReader(out))
	if err != nil || img.Bounds().Dx() != avatarSize || img.Bounds().Dy() != avatarSize {
		t.Fatalf("saída inesperada: %v %v", img, err)
	}
	if r, _, b, _ := img.At(20, 128).RGBA(); r < 0xd000 || b > 0x3000 {
		t.Errorf("recorte não é central: r=%x b=%x", r, b)
	}

	for name, data := range map[string][]byte{
		"vazio": nil, "svg quebrado": []byte("<svg onload=alert(1)>"), "html": []byte("<html><svg/></html>"),
		"grande demais": pngBytes(t, image.NewGray(image.Rect(0, 0, 6000, 6000))),
	} {
		if _, err := encodeAvatar(data); !errors.Is(err, ErrBadImage) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

func TestOrient(t *testing.T) {
	// Canto superior esquerdo marcado: para onde ele vai em cada orientação.
	const n = 3
	for o, want := range map[int]image.Point{
		1: {0, 0}, 2: {n, 0}, 3: {n, n}, 4: {0, n}, 5: {0, 0}, 6: {n, 0}, 7: {n, n}, 8: {0, n},
	} {
		src := image.NewRGBA(image.Rect(0, 0, n+1, n+1))
		src.SetRGBA(0, 0, color.RGBA{255, 0, 0, 255})
		if got := orient(src, o).RGBAAt(want.X, want.Y); got.R != 255 {
			t.Errorf("orientação %d: marca não está em %v", o, want)
		}
	}
}

func TestEncodeAvatarSVG(t *testing.T) {
	if _, err := exec.LookPath("rsvg-convert"); err != nil {
		t.Skip("rsvg-convert não instalado")
	}
	secret := filepath.Join(t.TempDir(), "segredo.png")
	white := image.NewGray(image.Rect(0, 0, 10, 10))
	for i := range white.Pix {
		white.Pix[i] = 255
	}
	if err := os.WriteFile(secret, pngBytes(t, white), 0o600); err != nil {
		t.Fatal(err)
	}
	center := func(svg string) (r, g, b uint32) {
		t.Helper()
		out, err := encodeAvatar([]byte(svg))
		if err != nil {
			t.Fatal(err)
		}
		img, err := jpeg.Decode(bytes.NewReader(out))
		if err != nil || img.Bounds().Dx() != avatarSize {
			t.Fatalf("a saída precisa ser JPEG: %v", err)
		}
		r, g, b, _ = img.At(avatarSize/2, avatarSize/2).RGBA()
		return r >> 8, g >> 8, b >> 8
	}
	const open = `<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" viewBox="0 0 30 10">`

	r, g, b := center(`<?xml version="1.0" encoding="ISO-8859-1"?><!-- x --><!DOCTYPE svg>` + open +
		`<script>alert(1)</script><rect width="30" height="10" fill="blue"/><rect x="10" width="10" height="10" fill="red"/></svg>`)
	if r < 230 || g > 30 || b > 30 {
		t.Errorf("centro = %d %d %d, esperado vermelho", r, g, b)
	}
	// Arquivos do servidor não podem aparecer no avatar.
	if r, _, _ := center(open + `<image width="30" height="10" preserveAspectRatio="none" xlink:href="file://` + secret + `"/></svg>`); r > 60 {
		t.Error("o SVG leu um arquivo do servidor")
	}
}

// Entidades que se expandem sem fim não podem travar o servidor.
func TestEncodeAvatarSVGBomb(t *testing.T) {
	if _, err := exec.LookPath("rsvg-convert"); err != nil {
		t.Skip("rsvg-convert não instalado")
	}
	var s strings.Builder
	s.WriteString(`<!DOCTYPE svg [<!ENTITY a0 "<g/>">`)
	for i := 1; i < 12; i++ {
		fmt.Fprintf(&s, `<!ENTITY a%d "%s">`, i, strings.Repeat(fmt.Sprintf("&a%d;", i-1), 10))
	}
	s.WriteString(`]><svg xmlns="http://www.w3.org/2000/svg" width="9" height="9">&a11;</svg>`)
	if _, err := encodeAvatar([]byte(s.String())); !errors.Is(err, ErrBadImage) {
		t.Errorf("err = %v", err)
	}
}
