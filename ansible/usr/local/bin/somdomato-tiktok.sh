#!/usr/bin/env bash
# Retransmite um mount do Icecast para uma TikTok LIVE via RTMP.
#
# O TikTok só aceita vídeo, então o ffmpeg gera um quadro vertical (720x1280)
# com fundo sólido, nome da rádio, "tocando agora" (lido do status do Icecast)
# e uma forma de onda animada a partir do próprio áudio.
#
# Configuração via EnvironmentFile (/etc/default/somdomato-tiktok):
#   TIKTOK_RTMP_URL, TIKTOK_STREAM_KEY, TIKTOK_MOUNT, TIKTOK_LABEL, TIKTOK_SITE
set -euo pipefail

: "${TIKTOK_RTMP_URL:?TIKTOK_RTMP_URL não definido}"
: "${TIKTOK_STREAM_KEY:?TIKTOK_STREAM_KEY não definido}"
MOUNT="${TIKTOK_MOUNT:-geral}"
LABEL="${TIKTOK_LABEL:-Geral}"
SITE="${TIKTOK_SITE:-somdomato.com}"
ICECAST="${ICECAST_URL:-http://127.0.0.1:8000}"

STATE="${RUNTIME_DIRECTORY:-/run/somdomato-tiktok}"
NP_TITLE="$STATE/title.txt"
NP_ARTIST="$STATE/artist.txt"

FONT_BOLD=/usr/share/fonts/truetype/dejavu/DejaVuSans-Bold.ttf
FONT_REG=/usr/share/fonts/truetype/dejavu/DejaVuSans.ttf

# Trunca para caber na largura do vídeo (drawtext não quebra linha).
trunc() {
  local s="$1" max="$2"
  if (( ${#s} > max )); then s="${s:0:max-1}…"; fi
  printf '%s' "${s:- }"
}

# Escrita atômica: o drawtext relê o arquivo e não pode pegá-lo pela metade.
write_atomic() {
  printf '%s' "$2" > "$1.tmp"
  mv -f "$1.tmp" "$1"
}

update_now_playing() {
  local raw artist title
  raw="$(curl -fsS --max-time 3 "$ICECAST/status-json.xsl" 2>/dev/null \
    | jq -r --arg m "/$MOUNT" '
        .icestats.source
        | if type == "array" then . else [.] end
        | map(select(.listenurl // "" | endswith($m)))
        | .[0].title // empty' 2>/dev/null || true)"

  if [[ "$raw" == *" - "* ]]; then
    artist="${raw%% - *}"
    title="${raw#* - }"
  else
    artist=""
    title="${raw:-Som do Mato}"
  fi

  write_atomic "$NP_TITLE" "$(trunc "$title" 24)"
  write_atomic "$NP_ARTIST" "$(trunc "$artist" 28)"
}

mkdir -p "$STATE"
update_now_playing
( while sleep 5; do update_now_playing; done ) &

ACCENT=0xf2c14e
FILTER="
color=c=0x14301c:s=720x1280:r=30[bg];
[0:a]aformat=channel_layouts=mono,showwaves=s=720x240:mode=cline:rate=30:draw=full:colors=${ACCENT}[waves];
[bg][waves]overlay=0:780:shortest=1,
drawtext=fontfile=${FONT_BOLD}:text='Som do Mato':fontsize=72:fontcolor=white:x=(w-text_w)/2:y=200,
drawtext=fontfile=${FONT_REG}:text='${LABEL}':fontsize=40:fontcolor=${ACCENT}:x=(w-text_w)/2:y=300,
drawtext=fontfile=${FONT_REG}:text='TOCANDO AGORA':fontsize=28:fontcolor=0xbbbbbb:x=(w-text_w)/2:y=520,
drawtext=fontfile=${FONT_BOLD}:textfile=${NP_TITLE}:reload=30:expansion=none:fontsize=44:fontcolor=white:x=(w-text_w)/2:y=570,
drawtext=fontfile=${FONT_REG}:textfile=${NP_ARTIST}:reload=30:expansion=none:fontsize=36:fontcolor=0xdddddd:x=(w-text_w)/2:y=640,
drawtext=fontfile=${FONT_REG}:text='${SITE}':fontsize=36:fontcolor=white:x=(w-text_w)/2:y=1120[v]
"

# -preset superfast (era veryfast): o quadro é quase estático (só a forma de
# onda se mexe), então 2000k sobram mesmo com compressão pior, e o x264 gasta
# bem menos CPU — CPU que o Liquidsoap precisa (ver somdomato-tiktok.service).
#
# Sem `exec`: o laço de "tocando agora" roda em background e o systemd mata
# o cgroup inteiro ao parar a unit.
ffmpeg -hide_banner -loglevel warning -nostdin \
  -reconnect 1 -reconnect_streamed 1 -reconnect_on_network_error 1 -reconnect_delay_max 10 \
  -i "$ICECAST/$MOUNT" \
  -filter_complex "$FILTER" \
  -map "[v]" -map 0:a \
  -c:v libx264 -preset superfast -profile:v main -pix_fmt yuv420p \
  -r 30 -g 60 -keyint_min 60 -sc_threshold 0 \
  -b:v 2000k -maxrate 2000k -bufsize 4000k \
  -c:a aac -b:a 128k -ar 44100 -ac 2 \
  -f flv "${TIKTOK_RTMP_URL%/}/${TIKTOK_STREAM_KEY}"
