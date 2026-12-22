package audiofile

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
)

const (
	// normalSampleRate/normalChannels são o padrão do stream (ver
	// ansible/etc/liquidsoap): guardar mais que isso só ocupa disco.
	normalSampleRate = 44100
	normalChannels   = 2

	// maxVorbisCopyBitrate é o teto (bps) para manter um Ogg Vorbis como
	// veio, sem reencodar — cobre a variação do VBR em torno dos 192 kbps
	// de VorbisQuality.
	maxVorbisCopyBitrate = 224_000

	// maxCoverBytes: capas embutidas maiores que isso são reduzidas.
	maxCoverBytes = 200 << 10
)

// ErrInvalidAudio indica conteúdo que não pôde ser lido como áudio.
var ErrInvalidAudio = errors.New("audiofile: arquivo de áudio inválido")

// MatchesSignature confere os primeiros bytes do arquivo — evita aceitar,
// por exemplo, uma imagem renomeada para .mp3.
func MatchesSignature(f Format, head []byte) bool {
	switch f {
	case FormatOGG:
		return bytes.HasPrefix(head, []byte("OggS"))
	case FormatMP3:
		// Tag ID3v2 ou frame MPEG direto (sync de 11 bits).
		return bytes.HasPrefix(head, []byte("ID3")) ||
			(len(head) >= 2 && head[0] == 0xFF && head[1]&0xE0 == 0xE0)
	}
	return false
}

type audioInfo struct {
	codec      string
	sampleRate int
	channels   int
	bitrate    int     // bps, média do arquivo
	duration   float64 // segundos
}

// inputArgs força o demuxer do formato declarado e só permite arquivos
// locais: sem isso, uma playlist disfarçada de áudio faria o ffmpeg abrir
// URLs ou outros arquivos do servidor.
func inputArgs(f Format, path string) []string {
	return []string{"-protocol_whitelist", "file", "-f", string(f), "-i", path}
}

func (t *Transcoder) probe(ctx context.Context, path string, f Format) (audioInfo, error) {
	var info audioInfo
	args := append([]string{"-v", "error", "-select_streams", "a:0",
		"-show_entries", "stream=codec_name,sample_rate,channels:format=duration,bit_rate",
		"-of", "json"}, inputArgs(f, path)...)
	out, err := exec.CommandContext(ctx, t.ffprobePath, args...).Output()
	if err != nil {
		if ctx.Err() != nil {
			return info, ctx.Err()
		}
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return info, fmt.Errorf("%w: ffprobe: %s", ErrInvalidAudio, strings.TrimSpace(string(exitErr.Stderr)))
		}
		return info, fmt.Errorf("executando ffprobe: %w", err)
	}
	var raw struct {
		Streams []struct {
			Codec      string `json:"codec_name"`
			SampleRate string `json:"sample_rate"`
			Channels   int    `json:"channels"`
		} `json:"streams"`
		Format struct {
			Duration string `json:"duration"`
			BitRate  string `json:"bit_rate"`
		} `json:"format"`
	}
	if err := json.Unmarshal(out, &raw); err != nil {
		return info, fmt.Errorf("lendo saída do ffprobe: %w", err)
	}
	if len(raw.Streams) == 0 {
		return info, fmt.Errorf("%w: sem trilha de áudio", ErrInvalidAudio)
	}
	s := raw.Streams[0]
	info.codec, info.channels = s.Codec, s.Channels
	info.sampleRate, _ = strconv.Atoi(s.SampleRate)
	info.bitrate, _ = strconv.Atoi(raw.Format.BitRate)
	info.duration, _ = strconv.ParseFloat(raw.Format.Duration, 64)
	return info, nil
}

// Normalize grava em dst a versão de src no padrão dos arquivos da rádio:
// Ogg Vorbis (VorbisQuality), 44,1 kHz, estéreo, sem metadados nem capa (as
// tags são gravadas depois, via WriteTags). Um Ogg Vorbis que já está nesse
// padrão tem o áudio copiado sem reencodar, para não perder qualidade.
//
// Só processa até maxSeconds+1 segundos; o chamador compara a duração
// devolvida com o próprio limite. Conteúdo ilegível retorna ErrInvalidAudio.
// Em qualquer erro dst é removido.
func (t *Transcoder) Normalize(ctx context.Context, src string, f Format, dst string, maxSeconds int) (seconds float64, err error) {
	if t == nil || t.ffmpegPath == "" || t.ffprobePath == "" {
		return 0, errors.New("transcoder não configurado (ffmpeg/ffprobe)")
	}
	defer func() {
		if err != nil {
			os.Remove(dst)
		}
	}()

	in, err := t.probe(ctx, src, f)
	if err != nil {
		return 0, err
	}

	args := append([]string{"-hide_banner", "-nostdin", "-loglevel", "error"}, inputArgs(f, src)...)
	args = append(args, "-map", "0:a:0", "-map_metadata", "-1", "-map_chapters", "-1",
		"-t", strconv.Itoa(maxSeconds+1))
	if in.codec == "vorbis" && in.sampleRate == normalSampleRate && in.channels == normalChannels &&
		in.bitrate > 0 && in.bitrate <= maxVorbisCopyBitrate {
		args = append(args, "-c:a", "copy")
	} else {
		args = append(args, "-c:a", "libvorbis", "-q:a", strconv.Itoa(VorbisQuality),
			"-ar", strconv.Itoa(normalSampleRate), "-ac", strconv.Itoa(normalChannels), "-threads", "1")
	}
	args = append(args, "-f", "ogg", "-y", dst)

	if out, err := exec.CommandContext(ctx, t.ffmpegPath, args...).CombinedOutput(); err != nil {
		if ctx.Err() != nil {
			return 0, ctx.Err()
		}
		return 0, fmt.Errorf("%w: ffmpeg: %v (%s)", ErrInvalidAudio, err, strings.TrimSpace(string(out)))
	}
	if err := checkOggVorbis(dst); err != nil {
		return 0, fmt.Errorf("%w: saída do ffmpeg: %v", ErrInvalidAudio, err)
	}
	// Duração medida na saída: a de um MP3 VBR sem cabeçalho Xing é só uma
	// estimativa, a do Ogg é exata.
	res, err := t.probe(ctx, dst, FormatOGG)
	if err != nil {
		return 0, err
	}
	return res.duration, nil
}

// ShrinkCover reduz uma capa embutida grande para um JPEG de até 600px de
// largura. Capas já pequenas voltam intactas; se a imagem não puder ser
// lida, devolve nil (a música fica sem capa embutida).
func (t *Transcoder) ShrinkCover(ctx context.Context, data []byte, mime string) ([]byte, string) {
	if len(data) <= maxCoverBytes {
		return data, mime
	}
	cmd := exec.CommandContext(ctx, t.ffmpegPath, "-hide_banner", "-loglevel", "error",
		"-protocol_whitelist", "pipe", "-i", "pipe:0",
		"-frames:v", "1", "-vf", "scale='min(600,iw)':-2", "-c:v", "mjpeg", "-q:v", "4",
		"-f", "image2pipe", "pipe:1")
	cmd.Stdin = bytes.NewReader(data)
	out, err := cmd.Output()
	if err != nil || len(out) == 0 {
		return nil, ""
	}
	return out, "image/jpeg"
}
