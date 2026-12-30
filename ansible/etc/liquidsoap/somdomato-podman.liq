# Dev/Podman: o AutoDJ e os pedidos são alimentados pelo backend Go (não
# mais Next.js), via /internal/music e /internal/music/started, protegidos
# por X-Internal-Token (ver api/internal/httpserver/internal_radio.go).
#
# A API roda nativa no host (via `make air`), não em container — por isso
# aponta pra host.containers.internal (porta 3001, a app real por trás do
# proxy do air em :3000; ver .air.toml) em vez de um hostname de serviço.
settings.init.allow_root := true

# Filas do agendador: por padrão (fast_queues=0) as tarefas "rápidas" e as
# bloqueantes dividem as mesmas 5 filas genéricas. Os http.get de cada
# request.dynamic (até 10s cada) e as notificações de início (até 5
# tentativas de 10s) ocupavam essas filas quando a API ficava lenta ou
# reiniciava no deploy, e a resolução da próxima faixa esperava atrás delas:
# a faixa acabava sem sucessora pronta e a rádio caía no silêncio do mksafe
# — a "travada". Com filas dedicadas às tarefas rápidas, o que é bloqueante
# vai em thread.run(fast=false), com prioridade abaixo das resoluções.
settings.scheduler.fast_queues := 2

api_base = "http://host.containers.internal:3001"
internal_token = environment.get("RADIO_INTERNAL_TOKEN")

live = input.harbor("aovivo", port=8010, user="dj", password="hackme-dev-only")

# Conversa com a API pelo cliente HTTP e pelo parser JSON nativos, sem
# curl/jq: no Liquidsoap 2.3, process.read.lines/process.run perdem o stdout
# de forma intermitente (≈30% das chamadas, mesmo sem concorrência). Com
# curl+jq isso fazia o path vir vazio, a faixa já servida pela API era
# descartada (virava "skipped") e comerciais/vinhetas sumiam da rádio.

# Escapa aspas/barras para os valores entre aspas do protocolo annotate:.
def annotate_value(s) =
  s = string.replace(pattern="\\\\", fun (_) -> "\\\\", s)
  string.replace(pattern="\"", fun (_) -> "\\\"", s)
end

def next(genre) =
  def request_function() =
    api_url = "#{api_base}/internal/music?genre=#{genre}"
    resp = http.get(timeout=10., headers=[("X-Internal-Token", internal_token)], api_url)
    if resp.status_code != 200 then
      log("[#{genre}] API respondeu HTTP #{resp.status_code} - aguardando 5s")
      null()
    else
      try
        let json.parse (track :
          {
            id?: int,
            title?: string,
            artist?: string,
            path?: string,
            isJingle?: bool,
            wasRequested?: bool
          }
        ) = resp
        path = track.path ?? ""
        if path == "" then
          log("[#{genre}] Nenhuma música retornada pela API - aguardando 5s")
          null()
        else
          title = annotate_value(track.title ?? "")
          artist = annotate_value(track.artist ?? "")
          song_id = string(track.id ?? 0)
          was_requested = if track.wasRequested ?? false then "1" else "0" end
          is_jingle = if track.isJingle ?? false then "1" else "0" end
          uri = "annotate:title=\"#{title}\",artist=\"#{artist}\",song_id=\"#{song_id}\",was_requested=\"#{was_requested}\",is_jingle=\"#{is_jingle}\":#{path}"
          request.create(uri)
        end
      catch err do
        log("[#{genre}] Resposta inválida da API: #{err.message} - aguardando 5s")
        null()
      end
    end
  end

  request.dynamic(id="next_#{genre}", retry_delay=5.0, timeout=60.0, request_function)
end

# Confirma à API que a faixa começou. Fora do clock (thread.run): on_track
# roda na thread de streaming, compartilhada pelas cinco rádios — uma chamada
# bloqueante aqui (API lenta ou reiniciando no deploy) congelaria todas as
# streams. Tenta até 5 vezes, a cada 2s, para não perder a troca durante um
# restart da API; a API ignora confirmações duplicadas ou já superadas (ver
# queue.ErrStaleConfirmation), então repetir é seguro.
def notify_started(genre, m) =
  song_id = m["song_id"]
  was_requested = m["was_requested"]
  is_jingle = m["is_jingle"]
  if song_id != "" and song_id != "0" and song_id != "null" and is_jingle != "1" then
    api_url = "#{api_base}/internal/music/started?songId=#{song_id}&genre=#{genre}&wasRequested=#{was_requested}"
    def rec attempt(n) =
      resp = http.post(timeout=10., data="", headers=[("X-Internal-Token", internal_token)], api_url)
      if resp.status_code != 200 then
        if n < 5 then
          thread.run(fast=false, delay=2., fun () -> attempt(n + 1))
        else
          log("[#{genre}] Falha ao notificar início de songId=#{song_id}: HTTP #{resp.status_code}")
        end
      end
    end
    thread.run(fast=false, fun () -> attempt(1))
  end
end

autodj_geral = next("geral")
autodj_gaucha = next("gaucha")
autodj_modao = next("modao")
autodj_arrocha = next("arrocha")
autodj_romantico = next("romantico")

autodj_geral.on_track(fun (m) -> notify_started("geral", m))
autodj_gaucha.on_track(fun (m) -> notify_started("gaucha", m))
autodj_modao.on_track(fun (m) -> notify_started("modao", m))
autodj_arrocha.on_track(fun (m) -> notify_started("arrocha", m))
autodj_romantico.on_track(fun (m) -> notify_started("romantico", m))

queue = request.queue(id="manual_queue")

# Com flush=true, descarta as faixas que o request.dynamic já pré-carregou
# e busca uma nova em /internal/music ANTES de pular — usado pelo "Tocar" do
# admin, que acabou de colocar a música escolhida na cabeça da fila. Sem
# isso, o skip tocaria a faixa pré-carregada, não a escolhida.
#
# Roda fora do handler HTTP (thread.run): s.fetch() faz o http.get na API e
# resolve a faixa — segundos, às vezes — e o handler roda nas filas do
# harbor, as mesmas que alimentam o input "aovivo". Respondemos 200 logo e
# o skip acontece assim que a nova faixa estiver pronta.
def skip_source(s, flush) =
  def run() =
    if flush then
      old = s.queue()
      s.set_queue([])
      list.iter(request.destroy, old)
      ignore(s.fetch())
    end
    s.skip()
  end
  thread.run(fast=false, run)
end

def skip_genre(genre, flush) =
  if genre == "geral" then
    skip_source(autodj_geral, flush)
    true
  elsif genre == "gaucha" then
    skip_source(autodj_gaucha, flush)
    true
  elsif genre == "modao" then
    skip_source(autodj_modao, flush)
    true
  elsif genre == "arrocha" then
    skip_source(autodj_arrocha, flush)
    true
  elsif genre == "romantico" then
    skip_source(autodj_romantico, flush)
    true
  else
    false
  end
end

# POST /skip?genre=X[&flush=1] — pula a faixa atual do AutoDJ da stream (o
# autodj já inclui os pedidos: a próxima vem de /internal/music, que
# prioriza a fila de pedidos). Sem `genre` mantém o comportamento antigo
# (geral). Exige o mesmo X-Internal-Token das rotas /internal da API.
def skip_handler(request, response) =
  genre = list.assoc(default="geral", "genre", request.query)
  flush = list.assoc(default="0", "flush", request.query) == "1"
  if list.assoc(default="", "x-internal-token", request.headers) != internal_token then
    response.status_code(403)
    response.content_type("text/plain")
    response.html("acesso restrito")
  elsif skip_genre(genre, flush) then
    log("[#{genre}] Skip solicitado pelo admin (flush=#{flush})")
    response.status_code(200)
    response.content_type("text/plain")
    response.html("OK")
  else
    response.status_code(400)
    response.content_type("text/plain")
    response.html("genre inválido")
  end
end

harbor.http.register(port=8081, method="POST", "/skip", skip_handler)

radio_geral = fallback(track_sensitive=false, [live, queue, autodj_geral])
radio_gaucha = mksafe(autodj_gaucha)
radio_modao = mksafe(autodj_modao)
radio_arrocha = mksafe(autodj_arrocha)
radio_romantico = mksafe(autodj_romantico)

output.icecast(%mp3(bitrate=128, samplerate=44100, id3v2=true),
  name="Som do Mato - Geral", genre="Sertanejo",
  host="icecast", port=8000, password="hackme-dev-only", mount="/geral",
  encoding="UTF-8", mksafe(radio_geral))

output.icecast(%mp3(bitrate=128, samplerate=44100, id3v2=true),
  name="Som do Mato - Gaúcha", genre="Gaúcha",
  host="icecast", port=8000, password="hackme-dev-only", mount="/gaucha",
  encoding="UTF-8", radio_gaucha)

output.icecast(%mp3(bitrate=128, samplerate=44100, id3v2=true),
  name="Som do Mato - Modão", genre="Modão",
  host="icecast", port=8000, password="hackme-dev-only", mount="/modao",
  encoding="UTF-8", radio_modao)

output.icecast(%mp3(bitrate=128, samplerate=44100, id3v2=true),
  name="Som do Mato - Arrocha", genre="Arrocha",
  host="icecast", port=8000, password="hackme-dev-only", mount="/arrocha",
  encoding="UTF-8", radio_arrocha)

output.icecast(%mp3(bitrate=128, samplerate=44100, id3v2=true),
  name="Som do Mato - Romântico", genre="Romântico",
  host="icecast", port=8000, password="hackme-dev-only", mount="/romantico",
  encoding="UTF-8", radio_romantico)
