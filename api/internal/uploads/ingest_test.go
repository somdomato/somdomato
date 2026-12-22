package uploads

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dhowden/tag"
	"github.com/somdomato/somdomato/api/internal/audiofile"
)

func neverExists(string, string) (bool, error) { return false, nil }

func requireTranscoder(t *testing.T) *audiofile.Transcoder {
	t.Helper()
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe ausente")
	}
	tr, err := audiofile.NewTranscoder()
	if err != nil {
		t.Skip("ffmpeg ausente")
	}
	return tr
}

// gen gera áudio com ffmpeg e devolve o conteúdo.
func gen(t *testing.T, ext string, args ...string) []byte {
	t.Helper()
	path := filepath.Join(t.TempDir(), "in"+ext)
	full := append([]string{"-loglevel", "error", "-nostdin", "-f", "lavfi"}, args...)
	if out, err := exec.Command("ffmpeg", append(full, path)...).CombinedOutput(); err != nil {
		t.Skipf("ffmpeg: %v %s", err, out)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func probe(t *testing.T, path string) string {
	t.Helper()
	out, err := exec.Command("ffprobe", "-v", "error", "-select_streams", "a:0",
		"-show_entries", "stream=codec_name,sample_rate,channels", "-of", "csv=p=0", path).CombinedOutput()
	if err != nil {
		t.Fatalf("ffprobe: %v %s", err, out)
	}
	return strings.TrimSpace(string(out))
}

func audioMD5(t *testing.T, path string) string {
	t.Helper()
	out, err := exec.Command("ffmpeg", "-v", "error", "-i", path, "-map", "0:a", "-c", "copy", "-f", "md5", "-").CombinedOutput()
	if err != nil {
		t.Fatalf("md5: %v %s", err, out)
	}
	return string(out)
}

func TestPrepareFileNormalizes(t *testing.T) {
	tr := requireTranscoder(t)
	mp3 := gen(t, ".mp3", "-i", "sine=duration=3:sample_rate=48000", "-ac", "1", "-c:a", "libmp3lame",
		"-metadata", "title=Canção Boa", "-metadata", "artist=João & Zé")
	opus := gen(t, ".ogg", "-i", "sine=duration=3", "-c:a", "libopus")

	for name, tc := range map[string]struct {
		in            FileInput
		title, artist string
	}{
		"mp3 pelas tags":            {FileInput{Filename: "x.MP3", Src: bytes.NewReader(mp3)}, "Canção Boa", "João & Zé"},
		"formulário tem prioridade": {FileInput{Filename: "x.mp3", Title: "Outra", Src: bytes.NewReader(mp3)}, "Outra", "João & Zé"},
		"oga opus pelo nome":        {FileInput{Filename: "Dupla - Moda.oga", Src: bytes.NewReader(opus)}, "Moda", "Dupla"},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			got, err := prepareFile(context.Background(), tr, dir, tc.in, neverExists)
			if err != nil {
				t.Fatal(err)
			}
			if got.Title != tc.title || got.Artist != tc.artist || got.Duration != 3 {
				t.Errorf("metadados: %+v", got)
			}
			if p := probe(t, got.Path); p != "vorbis,44100,2" {
				t.Errorf("formato = %s", p)
			}
			f, err := os.Open(got.Path)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			meta, err := tag.ReadFrom(f)
			if err != nil || meta.Title() != tc.title || meta.Artist() != tc.artist {
				t.Errorf("tags gravadas: %v %v", meta, err)
			}
			if st, _ := f.Stat(); st.Mode().Perm() != 0o644 {
				t.Errorf("permissão = %v", st.Mode())
			}
			if entries, _ := os.ReadDir(dir); len(entries) != 1 || filepath.Ext(got.Path) != ".ogg" {
				t.Errorf("sobraram temporários: %v", entries)
			}
		})
	}
}

func TestPrepareFileKeepsStandardVorbis(t *testing.T) {
	tr := requireTranscoder(t)
	ogg := gen(t, ".ogg", "-i", "sine=duration=3:sample_rate=44100", "-ac", "2", "-c:a", "libvorbis")
	src := filepath.Join(t.TempDir(), "src.ogg")
	if err := os.WriteFile(src, ogg, 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := prepareFile(context.Background(), tr, t.TempDir(),
		FileInput{Filename: "a.ogg", Title: "T", Artist: "A", Src: bytes.NewReader(ogg)}, neverExists)
	if err != nil {
		t.Fatal(err)
	}
	if audioMD5(t, src) != audioMD5(t, got.Path) {
		t.Error("áudio foi reencodado")
	}
}

func TestPrepareFileRejects(t *testing.T) {
	tr := requireTranscoder(t)
	mp3 := gen(t, ".mp3", "-i", "sine=duration=1", "-c:a", "libmp3lame")
	long := gen(t, ".mp3", "-i", "anullsrc=r=8000:cl=mono", "-t", "700", "-b:a", "8k", "-c:a", "libmp3lame")

	for name, tc := range map[string]struct {
		file   string
		data   []byte
		exists bool
		want   error
	}{
		"extensão":            {"A - B.png", mp3, false, ErrNotAudio},
		"imagem renomeada":    {"A - B.mp3", []byte("\x89PNG\r\n\x1a\n0000"), false, ErrNotAudio},
		"assinatura falsa":    {"A - B.mp3", []byte("ID3 isto não é áudio de verdade"), false, ErrNotAudio},
		"ogg falso":           {"A - B.ogg", []byte("OggS isto não é áudio"), false, ErrNotAudio},
		"vazio":               {"A - B.mp3", nil, false, ErrNotAudio},
		"sem artista":         {"faixa01.mp3", mp3, false, ErrMissingMeta},
		"duplicada":           {"A - B.mp3", mp3, true, ErrDuplicate},
		"mais de dez minutos": {"A - B.mp3", long, false, ErrTooLong},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			_, err := prepareFile(context.Background(), tr, dir, FileInput{Filename: tc.file, Src: bytes.NewReader(tc.data)},
				func(string, string) (bool, error) { return tc.exists, nil })
			if !errors.Is(err, tc.want) {
				t.Errorf("erro = %v, esperado %v", err, tc.want)
			}
			if entries, _ := os.ReadDir(dir); len(entries) != 0 {
				t.Errorf("sobraram arquivos: %v", entries)
			}
		})
	}
}

func TestPrepareFileShrinksCover(t *testing.T) {
	tr := requireTranscoder(t)
	big := gen(t, ".png", "-i", "nullsrc=size=1500x1500,geq=random(1)*255:128:128", "-frames:v", "1")
	path := filepath.Join(t.TempDir(), "a.mp3")
	if err := os.WriteFile(path, gen(t, ".mp3", "-i", "sine=duration=1", "-c:a", "libmp3lame"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := audiofile.WriteTags(path, audiofile.Tags{Title: "T", Artist: "A", Cover: big, CoverMIME: "image/png"}); err != nil {
		t.Fatal(err)
	}
	f, _ := os.Open(path)
	defer f.Close()
	got, err := prepareFile(context.Background(), tr, t.TempDir(), FileInput{Filename: "a.mp3", Src: f}, neverExists)
	if err != nil {
		t.Fatal(err)
	}
	out, _ := os.Open(got.Path)
	defer out.Close()
	meta, err := tag.ReadFrom(out)
	if err != nil || meta.Picture() == nil {
		t.Fatalf("capa perdida: %v", err)
	}
	if n := len(meta.Picture().Data); n >= len(big)/4 {
		t.Errorf("capa não reduzida: %d de %d", n, len(big))
	}
}
