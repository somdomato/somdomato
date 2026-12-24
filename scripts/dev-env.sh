# Env de dev local (fora do Podman) para `make air` / `make migrate` /
# `make seed` — pra ser usado com `. ./scripts/dev-env.sh`, nunca executado
# diretamente. Postgres/Icecast/Liquidsoap continuam no Podman (`make up`);
# só a API+HTMX roda nativa no host, então aponta pra localhost em vez dos
# hostnames de serviço do compose.
set -a
[ -f .env ] && . ./.env
set +a

export APP_ENV="${APP_ENV:-development}"
# 0.0.0.0, não 127.0.0.1: o Liquidsoap (container rootless, rede via pasta)
# chama a API em host.containers.internal:3001, que o pasta traduz para o
# endereço do host na rede — não para o loopback. Presa em 127.0.0.1, a API
# ficava inalcançável: todo /internal/music falhava (HTTP 523 no log do
# Liquidsoap), a rádio de dev não trocava de faixa e o "Tocar agora" do admin
# pulava para o vazio. O proxy do air (:3000) já escuta em todas as
# interfaces, então isso não amplia a exposição do ambiente de dev.
export HTTP_ADDR="${HTTP_ADDR:-0.0.0.0:3001}"
export DATABASE_URL="${DATABASE_URL:-postgres://${POSTGRES_USER:-sdm}:${POSTGRES_PASSWORD:-sdm_dev_only}@localhost:5432/${POSTGRES_DB:-sdm}?sslmode=disable}"
export MUSIC_PATH="${MUSIC_PATH:?defina MUSIC_PATH no .env}"
export COVERS_DIR="${COVERS_DIR:-$MUSIC_PATH/covers}"
export JINGLES_DIR="${JINGLES_DIR:-$MUSIC_PATH/vinhetas}"
export JWT_SECRET="${JWT_SECRET:-dev-change-me}"
export RADIO_INTERNAL_TOKEN="${RADIO_INTERNAL_TOKEN:-dev-change-me-too}"
export SUPER_ADMIN_NAME="${SUPER_ADMIN_NAME:-somdomato}"
export SUPER_ADMIN_EMAIL="${SUPER_ADMIN_EMAIL:-somdomato@somdomato.com}"
export SUPER_ADMIN_PASSWORD="${SUPER_ADMIN_PASSWORD:-somdomato}"
export ICECAST_STATUS_URL="${ICECAST_STATUS_URL:-http://localhost:8000/status-json.xsl}"
# Senha fixa do Icecast de dev (somdomato-podman.xml), não a do .env: aquela é
# a de produção, usada só pelo Ansible.
export ICECAST_ADMIN_PASSWORD="hackme-dev-only"
# O .env é o mesmo da produção: sem isto, a API de dev trocaria os banimentos
# reais da Cloudflare pelos do banco local.
export CLOUDFLARE_WAF_TOKEN=""
export BANS_FILE=""
# Contas: sempre o Ergo de dev (podman/compose.yml do repositório chat), nunca
# o de produção que estiver no .env.
export ERGO_API_URL="http://localhost:8089"
export ERGO_API_TOKEN="dev-only-site-api-token"
export CHAT_JWT_SECRET="dev-only-site-jwt-secret"
export GEOIP_DB_PATH="${GEOIP_DB_PATH:-tmp/GeoLite2-City.mmdb}"
export STREAM_BASE_URL="${STREAM_BASE_URL:-http://localhost:8000}"
