#!/usr/bin/env bash
# Mostra o estado da VPS de produção: recursos, serviços, Nginx, API, rádio,
# banco, certificados e erros recentes. Só leitura: nada é alterado no servidor.
#
# Uso: ./scripts/telescope.sh   (ou `make telescope`)
# O acesso SSH é o de ansible/inventory.ini. Variáveis opcionais:
#   HOST      usuário@host do SSH (precisa ser root)
#   SSH_PORT  porta do SSH
#   SINCE     período dos erros   (padrão "24 hours ago"; aceita o do journalctl)
#   MAX_LINES máximo de linhas de erro por serviço (padrão 10)
set -euo pipefail

INVENTORY="$(dirname "$0")/../ansible/inventory.ini"
inv() { sed -n "s/^vps .*ansible_$1=\([^ ]*\).*/\1/p" "$INVENTORY"; }

HOST="${HOST:-$(inv user)@$(inv host)}"
SSH_PORT="${SSH_PORT:-$(inv port)}"
SINCE="${SINCE:-24 hours ago}"
MAX_LINES="${MAX_LINES:-10}"
[[ "$MAX_LINES" =~ ^[0-9]+$ ]] || { echo "erro: MAX_LINES precisa ser um número." >&2; exit 1; }
COLOR=0
if [ -t 1 ] && [ -z "${NO_COLOR:-}" ]; then COLOR=1; fi

echo "Inspecionando $HOST..."
# shellcheck disable=SC2029 # os valores são expandidos aqui, já com %q
ssh ${SSH_PORT:+-p "$SSH_PORT"} -o ConnectTimeout=10 "$HOST" \
  "SINCE=$(printf %q "$SINCE") MAX_LINES=$MAX_LINES COLOR=$COLOR bash -s" <<'REMOTE'
export LC_ALL=C.UTF-8
if [ "$COLOR" = 1 ]; then R=$'\e[31m' G=$'\e[32m' Y=$'\e[33m' B=$'\e[1;36m' N=$'\e[0m'; else R='' G='' Y='' B='' N=''; fi
problems=0
title() { printf '\n%s── %s%s\n' "$B" "$1" "$N"; }
ok()    { printf '  %s✓%s %s\n' "$G" "$N" "$1"; }
warn()  { printf '  %s!%s %s\n' "$Y" "$N" "$1"; problems=$((problems + 1)); }
bad()   { printf '  %s✗%s %s\n' "$R" "$N" "$1"; problems=$((problems + 1)); }
prop()  { systemctl show "$1" -p "$2" --value; }
when()  { date -d "$1" '+%d/%m %H:%M'; }

[ "$(id -u)" = 0 ] || { echo "erro: o acesso SSH precisa ser root." >&2; exit 1; }

title "Sistema"
echo "  $(hostname) — $(uptime -p), carga $(cut -d' ' -f1-3 /proc/loadavg) em $(nproc) CPU(s)"
free -m | awk '/^Mem/ {printf "  Memória: %d de %d MB em uso\n", $2 - $7, $2} /^Swap/ && $2 {printf "  Swap: %d de %d MB em uso\n", $3, $2}'
while read -r pct size avail mount; do
  msg="Disco $mount: ${pct%\%}% de $size em uso, $avail livres"
  if [ "${pct%\%}" -ge 85 ]; then warn "$msg"; else ok "$msg"; fi
done < <(df -h -x tmpfs -x devtmpfs -x efivarfs -x overlay --output=pcent,size,avail,target | tail -n +2)
[ ! -e /run/reboot-required ] || warn "Reinício do sistema pendente (atualizações)"

title "Serviços"
units=(nginx somdomato-api somdomato-icecast somdomato-liquidsoap somdomato-tiktok somdomato-bans.path postgresql)
for u in "${units[@]}"; do
  if [ "$(prop "$u" LoadState)" != loaded ]; then
    if [ "$u" = somdomato-tiktok ]; then echo "  - $u: não instalado"; else bad "$u: não instalado"; fi
    continue
  fi
  state=$(prop "$u" ActiveState)
  if [ "$state" = active ]; then
    n=$(prop "$u" NRestarts)
    ok "$u: ativo desde $(when "$(prop "$u" ActiveEnterTimestamp)")$([ "${n:-0}" = 0 ] || echo ", $n reinício(s) automático(s)")"
  elif [ "$u" = somdomato-tiktok ] && [ "$state" = inactive ]; then
    echo "  - $u: parado"
  else
    bad "$u: $state"
  fi
done
while read -r u _; do [ -z "$u" ] || bad "Falhou: $u"; done < <(systemctl --failed --no-legend --plain)

title "Nginx"
if out=$(nginx -t 2>&1); then ok "Configuração em disco válida"
else bad "Configuração em disco inválida (o Nginx não sobe se reiniciar)"; grep -E 'emerg|crit' <<<"$out" | sed 's/^/      /'; fi

title "API"
exe=$(prop somdomato-api ExecStart | sed -n 's/.*path=\([^ ;]*\).*/\1/p')
app=${exe%/bin/*}
pid=$(prop somdomato-api MainPID)
if [ "${pid:-0}" != 0 ]; then
  started=$(date -d "$(prop somdomato-api ActiveEnterTimestamp)" +%s)
  for f in "$exe" "$app/.env"; do
    if [ "$(stat -c %Y "$f" 2>/dev/null || echo 0)" -gt "$started" ]; then
      warn "$f mudou depois que a API iniciou: falta reiniciar somdomato-api"
    fi
  done
  addr=$(ss -Hltnp | awk -v p="pid=$pid," 'index($0, p) {print $4; exit}')
  if [ -n "$addr" ]; then
    read -r code time < <(curl -s -o /dev/null -m 10 -w '%{http_code} %{time_total}\n' "http://$addr/")
    if [ "$code" = 200 ]; then ok "Responde em $addr: HTTP $code em ${time}s"; else bad "Em $addr: HTTP $code"; fi
  else bad "O processo não está escutando em nenhuma porta"; fi
else bad "Processo parado"; fi

title "Rádio"
if json=$(curl -sf -m 5 http://127.0.0.1:8000/status-json.xsl); then
  # O Icecast devolve um objeto quando há um só mountpoint e uma lista quando há vários.
  mounts=$(jq -r '.icestats.source // [] | if type == "array" then .[] else . end
    | "\(.listenurl | sub(".*/"; "/")): \(.listeners) ouvinte(s) — \(.title // .yp_currently_playing // "sem título")"' <<<"$json" 2>/dev/null)
  if [ -n "$mounts" ]; then while IFS= read -r m; do ok "$m"; done <<<"$mounts"
  else bad "Icecast no ar, mas sem nenhuma transmissão"; fi
else bad "O Icecast não respondeu na porta 8000"; fi

title "Banco"
psql_() { (cd / && runuser -u postgres -- psql -XAtF ' ' "$@") 2>/dev/null; }
if dbs=$(psql_ -c "select datname, replace(pg_size_pretty(pg_database_size(datname)), ' ', '') from pg_database where not datistemplate and datname <> 'postgres' order by 1"); then
  while read -r db size; do
    [ -n "$db" ] || continue
    mig=$(psql_ -d "$db" -c 'select version, dirty from schema_migrations limit 1')
    case "$mig" in
      *" t") bad "$db: $size, migração ${mig% *} incompleta (dirty)" ;;
      *" f") ok "$db: $size, migração ${mig% *}" ;;
      *)     ok "$db: $size" ;;
    esac
  done <<<"$dbs"
else bad "O PostgreSQL não respondeu"; fi

title "Certificados"
for c in /etc/letsencrypt/live/*/fullchain.pem; do
  [ -e "$c" ] || { warn "Nenhum certificado encontrado"; break; }
  name=$(basename "$(dirname "$c")")
  days=$((($(date -d "$(openssl x509 -enddate -noout -in "$c" | cut -d= -f2)" +%s) - $(date +%s)) / 86400))
  if [ "$days" -lt 0 ]; then bad "$name: vencido"
  elif [ "$days" -lt 21 ]; then warn "$name: vence em $days dias"
  else ok "$name: vence em $days dias"; fi
done

title "Erros recentes (desde: $SINCE)"
# A API e o Liquidsoap escrevem tudo com a mesma prioridade: filtra pelo texto.
found=0
for u in nginx somdomato-api somdomato-icecast somdomato-liquidsoap somdomato-bans; do
  log=$(journalctl -u "$u" --since "$SINCE" --no-pager -q -o short-iso 2>/dev/null |
    grep -iE '\b(error|erro|panic|fatal|emerg|crit|failed|falha|falhou)\b' | tail -n "$MAX_LINES" | cut -c1-220)
  [ -n "$log" ] || continue
  found=1
  echo "  $u:"; sed 's/^/    /' <<<"$log"
done
[ "$found" = 1 ] || ok "Nenhum"

echo
if [ "$problems" = 0 ]; then printf '%sTudo certo.%s\n' "$G" "$N"
else printf '%s%d ponto(s) de atenção acima (✗ ou !).%s\n' "$Y" "$problems" "$N"; fi
REMOTE
