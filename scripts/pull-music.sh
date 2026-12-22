#!/usr/bin/env bash
# Puxa as músicas da VPS para uma pasta local (rsync, só leitura no servidor),
# no formato original, convertidas para MP3 ou nos dois formatos.
#
#   <destino>/original/  cópia fiel do que está na VPS (OGG e MP3)
#   <destino>/mp3/       tudo em MP3 (o que já é MP3 na VPS não é reconvertido)
#
# Pode ser repetido à vontade: só baixa/converte o que é novo ou mudou. Nada
# é apagado no destino, mesmo que a música tenha saído da VPS.
#
# Uso: ./scripts/pull-music.sh   (ou `make pull-music`)
# Variáveis opcionais:
#   HOST       usuário@host do SSH      (padrão nginx@tyche, como no deploy)
#   SSH_PORT   porta do SSH             (padrão: a do ~/.ssh/config)
#   REMOTE_DIR pasta de músicas na VPS  (padrão /var/music/sdm)
#   LOCAL_DIR  destino sugerido no PC   (padrão ~/music/sdm)
#   JOBS       conversões simultâneas   (padrão: nº de CPUs)
set -euo pipefail

HOST="${HOST:-nginx@tyche}"
REMOTE_DIR="${REMOTE_DIR:-/var/music/sdm}"
REMOTE_DIR="${REMOTE_DIR%/}"
LOCAL_DIR="${LOCAL_DIR:-$HOME/music/sdm}"
JOBS="${JOBS:-$(getconf _NPROCESSORS_ONLN)}"

die() { echo "erro: $*" >&2; exit 1; }
need() { command -v "$1" >/dev/null || die "'$1' não encontrado — instale o pacote '$1'."; }

need gum
need rsync
need ssh

# ── Perguntas ────────────────────────────────────────────────────────────

FORMAT=$(gum choose --header "Em qual formato você quer as músicas?" \
  "Original (OGG)" "MP3" "Ambos")
case "$FORMAT" in
  Original*) want_original=1 want_mp3=0 ;;
  MP3)       want_original=0 want_mp3=1 ;;
  Ambos)     want_original=1 want_mp3=1 ;;
  *)         die "nenhum formato escolhido." ;;
esac
[ "$want_mp3" = 0 ] || need ffmpeg

DEST=$(gum input --header "Pasta de destino neste computador" \
  --value "$LOCAL_DIR")
case "$DEST" in "~" | "~/"*) DEST="$HOME${DEST#\~}" ;; esac
[ -n "$DEST" ] || die "pasta de destino vazia."
mkdir -p "$DEST"
DEST=$(cd "$DEST" && pwd)

work=$(mktemp -d)

# Uma só conexão SSH para a listagem e o rsync: a senha é pedida uma vez.
SSH_CMD="ssh${SSH_PORT:+ -p $SSH_PORT} -o ControlMaster=auto -o ControlPersist=10m -o ControlPath=$work/ssh"
cleanup() {
  # shellcheck disable=SC2086
  [ ! -S "$work/ssh" ] || $SSH_CMD -O exit "$HOST" 2>/dev/null || true
  rm -rf "$work"
}
trap cleanup EXIT

# ── Lista do que existe na VPS ───────────────────────────────────────────
# Vinhetas/comerciais e capas ficam de fora: aqui só interessam as músicas.

echo "==> Listando músicas em $HOST:$REMOTE_DIR..."
# shellcheck disable=SC2086 # SSH_CMD é dividido em palavras de propósito
$SSH_CMD "$HOST" "find $(printf %q "$REMOTE_DIR")/ \
  \( -path '*/vinhetas' -o -path '*/covers' -o -name '.*' \) -prune -o \
  -type f -size +0 \( -iname '*.ogg' -o -iname '*.mp3' \) -printf '%T@\t%s\t%P\n'" \
  </dev/null | sort -t "$(printf '\t')" -k3 > "$work/remote"
[ -s "$work/remote" ] || die "nenhuma música encontrada em $HOST:$REMOTE_DIR."

# Plano: mtime <TAB> origem <TAB> nome em mp3/. Se "x.ogg" e "x.mp3" existem
# na mesma pasta, o OGG vira "x.ogg.mp3" para um não sobrescrever o outro.
awk -F '\t' '
  { m[NR] = int($1); f[NR] = $3; seen[tolower($3)] = 1 }
  END {
    for (i = 1; i <= NR; i++) {
      out = f[i]
      if (tolower(out) ~ /\.ogg$/) {
        out = substr(out, 1, length(out) - 4) ".mp3"
        if (tolower(out) in seen) out = f[i] ".mp3"
      }
      printf "%d\t%s\t%s\n", m[i], f[i], out
    }
  }' "$work/remote" > "$work/plan"

# O MP3 local recebe a data do arquivo da VPS: data igual = já está em dia.
: > "$work/todo"
if [ "$want_mp3" = 1 ]; then
  while IFS=$'\t' read -r mtime src out; do
    if [ "$(date -r "$DEST/mp3/$out" +%s 2>/dev/null || true)" != "$mtime" ]; then
      printf '%s\0%s\0' "$src" "$out" >> "$work/todo"
    fi
  done < "$work/plan"
fi

if [ "$want_original" = 1 ]; then
  SRC="$DEST/original"
  cut -f2 "$work/plan" | tr '\n' '\0' > "$work/files"
else
  # Só MP3: os originais passam por uma pasta temporária e cada um é apagado
  # depois de convertido. Se for interrompido, a próxima vez aproveita.
  SRC="$DEST/.baixando"
  tr '\0' '\n' < "$work/todo" | awk 'NR % 2' | tr '\n' '\0' > "$work/files"
fi

total=$(awk -F '\t' '{ s += $2 } END { printf "%d músicas, %.1f GB", NR, s / 1e9 }' "$work/remote")
pending=$(($(tr -cd '\0' < "$work/todo" | wc -c) / 2))
echo "    Na VPS: $total"
[ "$want_mp3" = 0 ] || echo "    MP3 a gerar ou atualizar: $pending"
echo "    Destino: $DEST"
if [ "$want_original" = 0 ] && [ "$pending" = 0 ]; then
  echo "==> Tudo em dia, nada a baixar."
  exit 0
fi
gum confirm "Baixar agora?" --affirmative "Baixar" --negative "Cancelar" || exit 0

# ── Download ─────────────────────────────────────────────────────────────

echo "==> Baixando (só o que falta)..."
mkdir -p "$SRC"
rsync -rt -h -s --partial --info=progress2 --from0 --files-from="$work/files" \
  -e "$SSH_CMD" "$HOST:$REMOTE_DIR/" "$SRC/"

# ── Conversão ────────────────────────────────────────────────────────────

to_mp3() {
  local src="$SRC/$1" out="$DEST/mp3/$2" tmp
  tmp="$out.part"
  mkdir -p "$(dirname "$out")"
  case "$1" in
    *.[mM][pP]3) cp "$src" "$tmp" ;;
    *)
      # VBR V0 (~245 kbps), a maior qualidade VBR do MP3. No OGG as tags
      # ficam na trilha, não no arquivo — daí o map_metadata. Se a capa não
      # puder ir para o MP3, tenta de novo sem ela.
      local audio=(-map_metadata 0:s:a:0 -c:a libmp3lame -q:a 0 -id3v2_version 3 -f mp3 -y "$tmp")
      ffmpeg -nostdin -loglevel error -i "$src" -map 0:a:0 -map '0:v?' -c:v copy \
        -disposition:v attached_pic "${audio[@]}" 2>/dev/null ||
        ffmpeg -nostdin -loglevel error -i "$src" -map 0:a:0 "${audio[@]}"
      ;;
  esac && touch -r "$src" "$tmp" && mv -f "$tmp" "$out" || {
    rm -f "$tmp"
    echo "  ✗ $1" >&2
    return 1
  }
  [ "$KEEP" = 1 ] || rm -f "$src"
  echo "  ✓ $2"
}

if [ "$pending" -gt 0 ]; then
  echo "==> Gerando $pending MP3 ($JOBS por vez)..."
  export SRC DEST KEEP="$want_original"
  export -f to_mp3
  failed=0
  xargs -0 -n 2 -P "$JOBS" bash -c 'to_mp3 "$@"' _ < "$work/todo" || failed=1
  if [ "$want_original" = 0 ]; then
    find "$SRC" -depth -type d -empty -delete
  fi
  [ "$failed" = 0 ] || die "algumas músicas não foram convertidas (✗ acima); rode de novo para tentar só essas."
fi

echo "==> Pronto: $DEST"
