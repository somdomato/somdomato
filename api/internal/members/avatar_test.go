package members

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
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
		"vazio": nil, "svg": []byte("<svg onload=alert(1)>"),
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
