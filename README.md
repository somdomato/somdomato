# 🎧 Rádio Som do Mato

![Rádio Som do Mato](https://raw.githubusercontent.com/somdomato/somdomato/refs/heads/main/web/static/images/logo.svg "Rádio Som do Mato")

Infra-estrutura de audio para as massas.

| sistema | url | descrição |
| :--- | ---: | ---: |
| [Site](https://github.com/somdomato/somdomato) | [somdomato.com](https://somdomato.com) | Web Rádio Som do Mato |
| [Stream](https://github.com/somdomato/stream) | [radio.somdomato.com](https://radio.somdomato.com) | IceCast2 & LiquidSoap |
| [Chat](https://github.com/somdomato/chat) | [chat.somdomato.com](https://chat.somdomato.com) | Ergo IRC Server & Gamja IRC Web Client |
| [Mobile](https://github.com/somdomato/mobile) |  | Aplicativos iOS e Android da rádio |
| [Infra](https://github.com/somdomato/infra) |  | Imagens e contêineres do Podman e Ansible Playbooks para desenvolvimento local |

## Índice

- [Descrição](#descrição)
- [Escopo desta versão](#escopo-desta-versão)
- [Desenvolvimento local](#desenvolvimento-local)
- [Arquitetura](#arquitetura)
  - [Fluxo AutoDJ / pedidos (contrato com o Liquidsoap)](#fluxo-autodj--pedidos-contrato-com-o-liquidsoap)
  - [Aplicativo instalável (PWA, `/app`)](#aplicativo-instalável-pwa-app)
  - [Adereços do logo (`/admin/pagina-inicial#aderecos`)](#adereços-do-logo-adminpagina-inicialaderecos)
  - [Envio de músicas via Deezer (`/enviar`)](#envio-de-músicas-via-deezer-enviar)
  - [Formatos de áudio (MP3 e OGG) — `api/internal/audiofile`](#formatos-de-áudio-mp3-e-ogg--apiinternalaudiofile)
  - [Baixar as músicas da VPS (`make pull-music`)](#baixar-as-músicas-da-vps-make-pull-music)
  - [Inspecionar a VPS (`make telescope`)](#inspecionar-a-vps-make-telescope)
  - [Capas de artistas (`api/internal/artistcover`)](#capas-de-artistas-apiinternalartistcover)
  - [Sessões e logins do painel](#sessões-e-logins-do-painel)
  - [Contas dos ouvintes (`/conta`)](#contas-dos-ouvintes-conta)
  - [Acessos e banimentos (`/admin/estatisticas`)](#acessos-e-banimentos-adminestatisticas)
  - [Conectar os banimentos ao Nginx e à Cloudflare](#conectar-os-banimentos-ao-nginx-e-à-cloudflare)
    - [Nginx](#nginx)
    - [Cloudflare (opcional)](#cloudflare-opcional)
    - [Testar](#testar)
- [Produção](#produção)
  - [Configuração de produção no `.env`](#configuração-de-produção-no-env)
  - [Certificados e Cloudflare](#certificados-e-cloudflare)
  - [Deploy contínuo (GitHub Actions)](#deploy-contínuo-github-actions)
- [Testes](#testes)

## Descrição

Rádio online sertaneja: 5 streams (Icecast2 + Liquidsoap), AutoDJ com
rotação/proteções anti-repetição, pedidos ao vivo e painel administrativo.

Stack: **Go** (backend, `api/`) + **HTMX** (frontend server-rendered,
`web/`) + **Tailwind CSS v4** + **PostgreSQL**. Realtime via **SSE**
(Server-Sent Events), sem WebSocket/Socket.io. Dev local: postgres/icecast/
liquidsoap via **Podman**, API+HTMX nativa via **air** (`Makefile`);
produção provisionada via **Ansible**, sem containers.

## Escopo desta versão

Núcleo do rádio: streaming, AutoDJ (rotação + proteções de repetição),
pedidos, fila persistida (`queue_entries`), vinhetas, painel admin básico
(login, CRUD de músicas, tocar/pular, pedidos, vinhetas, usuários/papéis),
envio público de músicas novas via Deezer com aprovação automática por IA
(`/enviar`, ver seção própria abaixo).

Fora do escopo por enquanto (schema já preparado para adicionar depois):
likes, estatísticas detalhadas de acesso, painel admin para revisar/forçar
manualmente os uploads (hoje a decisão é 100% da IA).

## Desenvolvimento local

Requer [Podman](https://podman.io) e [Go](https://go.dev) 1.26+ (a API roda
nativa no host, ver `go.mod`).

```bash
cp .env.example .env   # ajuste MUSIC_PATH para seu catálogo local
make setup                # instala templ/tailwind/air e sobe postgres/icecast/liquidsoap
make seed                 # varre MUSIC_PATH (.mp3 e .ogg) e popula o catálogo
make dev                  # roda a API+HTMX localmente com hot-reload (air) + CSS em watch
```

Só postgres/icecast/liquidsoap rodam via Podman; a API Go (e o HTMX que ela
serve) roda nativa no host via [air](https://github.com/air-verse/air), sem
container — `make dev` sobe as duas coisas juntas, `make air` só a API (se
`make up` já estiver rodando à parte).

`.env` na raiz é a única fonte de configuração do projeto: o Make/Podman o
usa no desenvolvimento e o Ansible o usa ao provisionar a VPS. Não há
`podman/.env` nem `.env.production`. Os valores são específicos do ambiente:
antes de executar um provisionamento, confira a seção de produção do mesmo
arquivo. O `.env` contém segredos, é ignorado pelo Git e deve ter permissão
restrita (`chmod 600 .env`).

`DEEZER_ARL` e `GROQ_API_KEY` (também em `.env.example`) são opcionais —
sem eles a aplicação sobe normalmente e só a rota `/enviar` fica
desativada. Ver "Envio de músicas via Deezer" abaixo.

Para que os downloads de `/enviar` sejam gravados em OGG (padrão,
`AUDIO_FORMAT=ogg`), o host precisa ter o `ffmpeg` instalado — a API roda
nativa, fora de container: `sudo pacman -S ffmpeg` (Arch), `apt install
ffmpeg` (Debian/Ubuntu) ou `brew install ffmpeg` (Mac). Sem ele nada quebra:
a API loga um aviso no boot e os downloads continuam em MP3. Ver "Formatos
de áudio (MP3 e OGG)" abaixo.

- App: http://localhost:3000
- Rádio (Icecast): http://localhost:8000/geral
- `make logs` / `make logs-liquidsoap` — logs do Podman (postgres/icecast/liquidsoap)
- `make down` — parar os containers

Outros comandos úteis: `make templ` (gera `_templ.go`), `make css-watch`
(Tailwind em watch), `make test` (requer `DATABASE_URL` para os testes de
integração de `internal/queue`), `make lint`.

## Arquitetura

```
api/            Todo o código Go: entrypoints (cmd/), lógica de negócio e
                handlers HTTP (internal/). Nada aqui é importável fora do
                módulo — normal para código de backend.
web/            Tudo que o navegador consome: templates .templ, CSS
                (Tailwind v4), JS vendorizado (htmx + extensão SSE).
                Compilado para dentro do binário via go:embed.
ansible/        Provisionamento da VPS de produção (Postgres, Nginx,
                Icecast2, Liquidsoap nativos + binário Go via systemd).
podman/         SOMENTE dev local: compose com postgres/icecast/liquidsoap
                (a API roda nativa no host via air, não em container).
```

### Fluxo AutoDJ / pedidos (contrato com o Liquidsoap)

O Liquidsoap chama dois endpoints internos, protegidos por um header
`X-Internal-Token` (segredo compartilhado, `RADIO_INTERNAL_TOKEN`) em vez de
uma heurística de IP:

- `GET /internal/music?genre=X` — próxima faixa (comercial, vinheta ou música da fila). Comerciais
  (`jingles.kind = commercial`, arquivos em `JINGLES_DIR/comerciais`) são
  configurados em `/admin/comerciais`: a cada N músicas ou N minutos, ordem
  sequencial ou aleatória (sem repetir em seguida).
- `POST /internal/music/started?songId=&genre=&wasRequested=` — callback
  `on_track`: só aqui a música vira "current" e o evento SSE `song-changed`
  é publicado, garantindo que a UI só atualiza quando o ouvinte de fato
  ouve a nova faixa.

A fila (`queue_entries`) é uma timeline única por gênero:
`scheduled → pending → current → played | skipped`, com um índice único
parcial `(genre) WHERE status = 'current'` garantindo, no banco, no máximo
uma música tocando por gênero. Pedidos sempre têm prioridade sobre o AutoDJ
e ocupam posições negativas na fila. Detalhes e invariantes documentados em
`api/internal/queue/queue.go`.

### Aplicativo instalável (PWA, `/app`)

`/app` é a versão simplificada do site para celular: ouvir, programação,
pedidos e envio, numa página única (o áudio nunca é interrompido pela
navegação). Reaproveita `player.js`, os eventos SSE e os painéis do site; o
que é próprio está em `web/templates/app.templ`, `web/static/js/app.js` e
`web/css/app.css`.

- **Convite de instalação**: `web/templates/install.templ` + `install.js`.
  Aparece só em celulares fora do app; ao ser fechado, volta em 7 dias. As
  ilustrações do passo a passo são SVG no próprio template.
- **Manifesto e service worker**: `api/internal/httpserver/pwa.go`. O worker
  só controla `/app`: guarda `/static/` e mostra uma tela própria sem internet.
- Ícones e capturas em `web/static/images/app/` são cacheados como imutáveis:
  para trocar um deles, use um **nome de arquivo novo**.
- A instalação exige HTTPS (ou `localhost`).

### Adereços do logo (`/admin/pagina-inicial#aderecos`)

Em datas comemorativas o logo do topo (site e app; o do rodapé, não) ganha um enfeite animado: aparece 7 dias antes
e sai à meia-noite, no fim do dia comemorado, sempre em GMT-3 (Brasília).
Quando dois períodos se cruzam (Natal e Ano-novo), vale a data mais próxima.

- Calendário: `api/internal/ornaments`. Para criar uma data, acrescente um
  item em `All` e o SVG `web/static/images/aderecos/<ID>.svg`.
- Os SVGs usam `viewBox="-12 -12 88 88"`: o logo ocupa o quadrado 0–64 e
  sobram 12 de margem. As animações ficam no próprio arquivo e devem respeitar
  `prefers-reduced-motion`.
- `static/js/adereco.js` troca o enfeite na hora certa em páginas que ficaram
  abertas, consultando `GET /adereco` (`no-store`). Também confere ao usar
  "voltar" e ao retomar uma aba após mais de 10 minutos sem consulta.
- Cache: o SVG leva `?v=AssetVersion` (muda com qualquer alteração em
  `web/static`) e o HTML sai com `no-store` por padrão (`render`, em
  `helpers.go`).

### Envio de músicas via Deezer (`/enviar`)

Qualquer visitante pode buscar uma faixa no Deezer e pedir o download em
`/enviar`; a música entra automaticamente no catálogo se for aprovada por
IA. Todo o pipeline roda em processo, sem subprocess (ao contrário do
sistema antigo, que chamava o CLI `godeez`) — pensado para aguentar muitos
visitantes simultâneos gastando pouca RAM/CPU:

- **`api/internal/deezerdl`** — cliente Deezer próprio: autentica via cookie
  `DEEZER_ARL` (sessão cacheada em memória e reaproveitada entre downloads,
  não um login por faixa), resolve a URL de mídia e decripta o stream
  Blowfish direto para o arquivo em chunks fixos de 2KB (custo de memória
  constante, nunca bufferiza a faixa inteira). Não é um import do
  [`godeez`](https://github.com/mathismqn/godeez) — os pacotes de origem são
  `internal/` e não podem ser importados fora do módulo — é uma porta
  reduzida ao caminho de "uma faixa por ID", sob licença MIT (atribuição no
  cabeçalho do pacote).
- Um **semáforo global de 3 downloads simultâneos** enfileira rajadas de
  pedidos em vez de abrir N conexões contra a conta Deezer de uma vez; um
  **rate limit de 5 downloads/hora por IP** (mesmo teto do sistema antigo) e
  um **teto de 200 jobs em voo** protegem contra abuso vindo de muitos IPs
  diferentes. Buscas passam por um cache de 60s para não martelar a API
  pública do Deezer a cada tecla digitada.
- O progresso do download é transmitido via SSE (reaproveitando a mesma
  extensão htmx-sse usada no player) calculado a partir de bytes já
  gravados — nunca por parsing de texto de um processo filho.
- **`api/internal/uploads`** guarda a fila (`status`: `pending` →
  `evaluating` → `approved`/`rejected`) até a avaliação.
- **`api/internal/groqeval`** avalia cada upload via
  [Groq](https://console.groq.com) (API compatível com OpenAI,
  `GROQ_API_KEY` + `GROQ_MODEL`). Um único worker avalia uma faixa por vez.
  Como a chave é dividida com outros sistemas, toda chamada passa pela cota
  em `quota.go`, guardada no banco (reiniciar não zera): **no mínimo 5
  minutos entre chamadas e no máximo 40 em 24h**. Além disso, um 429 ou
  menos de 30% da cota diária da conta sobrando pausa as chamadas por pelo
  menos 1 hora, sem reprovar a faixa. Aprovada, a faixa entra direto em `songs` (com capa extraída das
  tags do próprio arquivo — ID3 no MP3, Vorbis comments no OGG); rejeitada
  ou com falha repetida (`MaxAttempts`), fica marcada como `rejected`.
- **Categoria.** Vale para envios pela busca, por arquivo e automáticos. No
  seletor, "Automática" usa a categoria mais comum das músicas que o artista
  já tem na rádio (consulta local, sem IA). Na avaliação, a mesma chamada à
  Groq recebe essas contagens e define a categoria; se a resposta não trouxer
  uma válida, fica a do acervo e, sem ela, "Geral". Uma categoria escolhida
  manualmente nunca é alterada pela IA.
- O Deezer sempre entrega MP3; com `AUDIO_FORMAT=ogg` (padrão) o arquivo é
  convertido para **Ogg Vorbis** antes de entrar na fila de avaliação. Ver
  a seção seguinte.

Sem `DEEZER_ARL`, a rota `/enviar/baixar` responde 503 e o resto da app
sobe normal. Sem `GROQ_API_KEY`, os uploads baixados ficam em `pending`
indefinidamente (nada quebra, só não são aprovados sozinhos).

**Envio direto de arquivo (`/admin/envios`).** Quem tem a permissão
`uploads:manage` também pode mandar um `.mp3`, `.ogg` ou `.oga` (até 50MB e
10 minutos) pelo formulário do painel (`uploads.CreateFromFile`). O conteúdo
é validado, não só a extensão, e normalizado por `audiofile.Normalize` para
Ogg Vorbis `-q:a 6`, 44,1 kHz, estéreo; um Ogg Vorbis que já está nesse
padrão (até 224 kbps) tem o áudio copiado sem reencodar. Capas embutidas
grandes são reduzidas. O volume não é alterado. O arquivo vai para a mesma
fila `pending` dos demais envios. Exige `ffmpeg`/`ffprobe` e sempre gera
`.ogg`, mesmo com `AUDIO_FORMAT=mp3`.

### Formatos de áudio (MP3 e OGG) — `api/internal/audiofile`

A rádio aceita dois formatos de arquivo, misturados livremente no mesmo
catálogo:

| Extensão | Conteúdo | Tags lidas/gravadas | Content-Type |
| :--- | :--- | :--- | :--- |
| `.mp3` | MPEG-1 Layer III | ID3v2 (capa em `APIC`) | `audio/mpeg` |
| `.ogg` | Ogg **Vorbis** (padrão para arquivos novos) ou Ogg Opus | Vorbis comments (capa em `METADATA_BLOCK_PICTURE`) | `audio/ogg` |

A extensão é o que decide o formato (sem diferenciar maiúsculas). Outras
extensões (`.flac`, `.m4a`, `.wav`, `.opus`...) continuam sendo ignoradas.
Todo código que depende de formato passa por `api/internal/audiofile` — é o
único lugar a mexer para aceitar um formato novo.

**Onde cada formato é aceito:**

- `make seed` (`api/cmd/seed`) e `make seed-jingles` (`api/cmd/seedjingles`)
  importam `.mp3` e `.ogg`. Título/artista/álbum vêm das tags (ID3 ou Vorbis
  comments, via `github.com/dhowden/tag`); sem tags, do nome do arquivo
  (`Artista - Título.ext`).
- Capa da música (`api/internal/cover`): extraída da tag `APIC` do MP3 ou do
  `METADATA_BLOCK_PICTURE` do OGG, no seed, na aprovação de envios e na
  primeira vez que a música toca.
- `GET /music/file/{id}` responde com o `Content-Type` do formato real.
- Editar uma música no admin regrava título/artista no próprio arquivo —
  ID3 no MP3, Vorbis comments no OGG. Renomear o arquivo **não** pode trocar
  a extensão (o formulário recusa: renomear não converte o áudio).
- Liquidsoap toca os dois: o pacote do Debian 13 (Liquidsoap 2.3) depende de
  `libvorbis`/`libogg`/`libopus` e FFmpeg, e a imagem de dev
  (`savonet/liquidsoap:v2.3.0`) também decodifica OGG.

**OGG como padrão para arquivos novos (`AUDIO_FORMAT`).** Vale
para os downloads de `/enviar` (arquivos enviados pelo painel são sempre
convertidos para OGG, ver acima). O Deezer só
entrega MP3, então com `AUDIO_FORMAT=ogg` (padrão quando a variável não é
definida) o fluxo de `deezerdl.Download` passa a ser:

1. decripta o MP3 para `<uploads>/*.part` (como antes);
2. converte com `ffmpeg` para `<uploads>/*.ogg.part` — `libvorbis`, VBR
   `-q:a 6` (~192 kbps), só a primeira trilha de áudio, sem metadados nem
   capa da origem, 1 thread;
3. valida a saída (cabeçalhos Vorbis + ao menos uma página de áudio) e apaga
   o MP3 temporário;
4. renomeia para `Artista - Título.ogg` e grava título, artista, ISRC e capa
   como Vorbis comments;
5. ajusta a permissão para `0644` (o Liquidsoap roda com outro usuário).

A conversão roda dentro do semáforo de downloads (no máximo 3 ffmpegs ao
mesmo tempo, 1 thread cada) e dentro do timeout de 5 minutos do job.

**Fallbacks (nenhum deles quebra o envio):**

- `ffmpeg` ausente no `PATH` → aviso no boot, downloads ficam em MP3;
- conversão falhou ou saída inválida → aviso no log
  (`conversão para OGG falhou, mantendo MP3`), aquele download fica em MP3;
- job cancelado/expirado durante a conversão → o download falha como já
  falhava antes, e nenhum temporário fica para trás;
- `AUDIO_FORMAT=mp3` → comportamento antigo, sem conversão.

`AUDIO_FORMAT` com valor inválido (qualquer coisa diferente de `ogg`/`mp3`)
impede a API de subir, com uma mensagem clara — melhor que gravar no formato
errado sem ninguém perceber.

**Por que Vorbis e `-q:a 6`.** É o codec OGG suportado em todo lugar
(Liquidsoap, navegadores, ffmpeg, `dhowden/tag`). Converter MP3→Vorbis é
lossy→lossy, então a qualidade fica bem acima do que chega ao ouvinte: o
stream do Icecast é MP3 de 128 kbps e reencoda tudo, de qualquer jeito. Na
prática não há perda audível na rádio; o arquivo fica um pouco menor que um
MP3 de 320 kbps.

**O que NÃO muda:**

- O **stream** continua MP3 (`%mp3(bitrate=128)` no Liquidsoap, URL
  `/<genero>.mp3`), por compatibilidade com o WebKit do iOS (ver
  `config.StreamURL`). OGG aqui se refere só aos arquivos em disco.
- Arquivos já existentes **não são convertidos**. MP3 e OGG convivem no
  catálogo para sempre; para converter o acervo manualmente, use `ffmpeg`
  e depois `make seed` (as entradas antigas apontam para o caminho `.mp3`
  e precisariam ser atualizadas/removidas no banco — não há ferramenta
  automática para isso).

**Gravação de Vorbis comments em Go puro** (`audiofile/ogg.go`). A
biblioteca de tags do projeto (`dhowden/tag`) só lê, e usar o `ffmpeg` para
regravar tags arriscaria perder a capa (ao ler, o ffmpeg transforma o
`METADATA_BLOCK_PICTURE` numa trilha de imagem, que um `-c copy` para OGG
não necessariamente preserva). A implementação faz o mesmo que o
`vorbiscomment -w`: remonta só as páginas de cabeçalho e copia as páginas
de áudio com o número de sequência ajustado e o CRC recalculado — bytes de
áudio, granule positions e flags ficam intactos. Os comentários existentes
são preservados; só as chaves gravadas (`TITLE`, `ARTIST`, `ISRC`,
`METADATA_BLOCK_PICTURE`) são substituídas. Por segurança, a escrita é
feita num temporário no mesmo diretório e só substitui o original por
rename atômico; qualquer arquivo fora do caso simples (CRC inválido, OGG
encadeado ou com mais de um stream, lixo no fim, codec que não seja
Vorbis/Opus) é recusado sem alterar o original. Os testes
(`go test ./api/internal/audiofile/`) cobrem arquivos sintéticos (incluindo
cabeçalhos e capas que ocupam várias páginas e arquivos corrompidos) e,
quando o `ffmpeg` está instalado, arquivos reais: conversão, gravação de
tags, releitura por `dhowden/tag` e decodificação limpa pelo ffmpeg.

**Ativando em produção.** O playbook instala o pacote `ffmpeg` (tag `base`)
e repassa `AUDIO_FORMAT` (padrão `ogg`) para o `.env` da API (tag `app`).
Num servidor já provisionado: `make provision-tags TAGS=base,app` — atenção,
a tag `base` também roda o `apt dist-upgrade` do sistema; se não quiser
isso agora, instale só o pacote (`apt install ffmpeg`) e rode
`make provision-tags TAGS=app`.

> ⚠️ **A tag `app` regrava o `.env` inteiro da API** a partir do `.env`
> local; ajustes feitos à mão na VPS se perdem (fica uma cópia ao lado do
> arquivo). Ver "Configuração de produção no `.env`". Se só precisa do
> ffmpeg, `apt install ffmpeg` no servidor basta: sem `AUDIO_FORMAT` no
> `.env` da API, o padrão já é `ogg`.

Depois do deploy, o log de boot da API não
deve mostrar o aviso `ffmpeg não foi encontrado`, e os arquivos de novos
envios em `$MUSIC_DIR/uploads/` passam a terminar em `.ogg`. Para voltar ao comportamento
antigo basta `AUDIO_FORMAT=mp3` no `.env` + `make provision-tags TAGS=app`.

### Baixar as músicas da VPS (`make pull-music`)

`scripts/pull-music.sh` copia as músicas da VPS para o computador local via
rsync e pergunta (com [`gum`](https://github.com/charmbracelet/gum)) o
formato — original, MP3 ou ambos — e a pasta de destino. Requer `gum`,
`rsync` e, para gerar MP3, `ffmpeg`. Rodar de novo só traz o que mudou; nada
é apagado, nem na VPS nem no destino. Usa `nginx@tyche` por padrão; para
outro servidor: `HOST=usuario@host make pull-music`.

### Inspecionar a VPS (`make telescope`)

`scripts/telescope.sh` mostra recursos, serviços, validade da configuração do
Nginx, API, transmissões, banco, certificados e erros recentes. Só lê, não
altera nada, e usa o acesso SSH de `ansible/inventory.ini`. Para mudar o
período e a quantidade de erros: `SINCE="2 hours ago" MAX_LINES=30 make telescope`.

### Capas de artistas (`api/internal/artistcover`)

Além da capa por música (extraída das tags do arquivo, `api/internal/cover`), cada
artista tem uma capa própria — usada nos cards de `/artistas` e no topo de
`/artistas/{artist}` — guardada na tabela `artist_covers` (chave livre
`artist_name`, o mesmo texto usado em `songs.artist`; não existe uma tabela
`artists` separada).

**Gatilho: só quando uma música toca de verdade.** Não há worker varrendo o
catálogo em busca de artistas sem capa — isso gastaria CPU/rede numa VPS
pequena por algo que pode esperar. Em vez disso, `handleMusicStarted`
(`api/internal/httpserver/internal_radio.go`), o callback `on_track` do
Liquidsoap, dispara `ArtistCoverResolver.Resolve(ctx, artist)` como
fire-and-forget assim que a música é confirmada como tocando — o mesmo
padrão já usado ali para a capa da própria música
(`resolveCoverAsync`). Se não houver tempo de aparecer *nessa* execução, a
capa fica pronta pra próxima vez que o artista tocar.

`Resolve` decide se vale a pena buscar antes de fazer qualquer chamada de
rede: sai cedo se a capa já foi definida manualmente (`is_manual`), se já
existe uma capa encontrada automaticamente, ou se a última tentativa sem
sucesso foi há menos de **7 dias** (`coverCooldown`, `last_attempt_at` +
`attempts`) — isso evita martelar as APIs externas toda vez que uma música
de um artista sem capa encontrável toca.

**Fontes, em ordem, parando na primeira que encontrar algo** (todas
públicas, sem chave de API):

1. **Deezer** (`api.deezer.com/search/artist`) — mesma API pública usada em
   `internal/deezerdl/search.go`, agora no endpoint de artista.
2. **iTunes Search API** (`itunes.apple.com/search`).
3. **Wikidata via MusicBrainz** — o fallback mais caro (até 4 requisições
   HTTP em cadeia), só tentado se as duas fontes anteriores falharem.
   MusicBrainz não serve foto de artista diretamente (Cover Art Archive é só
   de release), então a cadeia é: busca o artista no MusicBrainz → MBID →
   relações (`inc=url-rels`) → link para a entidade correspondente no
   Wikidata → claim `P18` (imagem) → arquivo resolvido via Wikimedia Commons
   (`Special:FilePath`). As chamadas ao MusicBrainz respeitam o limite de
   uso justo deles (~1 req/s) via um rate-gate simples no processo, com
   `User-Agent` identificando o app.

**Conversão e armazenamento.** A imagem baixada é gravada num arquivo
temporário, convertida para webp via `cwebp` (binário do pacote `webp`,
qualidade 78, redimensionada para no máximo 600px no maior lado) e movida
(rename atômico) para `[COVERS_DIR]/artistas/<slug-do-artista>/cover.webp`
— servida publicamente em `/covers/artistas/<slug>/cover.webp` pelo mesmo
`http.FileServer` que já serve as capas de música. `cwebp` é resolvido uma
vez via `exec.LookPath`; se ausente, a busca de capa de artista vira no-op
(loga um aviso, não impede o boot) — mesmo padrão de degradação usado para
`DEEZER_ARL`/`GROQ_API_KEY` ausentes. Em produção o pacote `webp` já é
instalado pelo Ansible; em dev local (a API roda nativa no host, não em
container) é preciso instalar manualmente: `brew install webp` (Mac) ou
`apt install webp` (Linux).

**Override manual no admin.** Em `/artistas/{artist}`, o admin pode enviar
uma imagem própria (`POST /admin/artistas/{artist}/capa`) — passa pelo mesmo
`SaveCover` (temp → webp → path final) e marca `is_manual = true`: a partir
daí `Resolve` nunca mais sobrescreve esse artista automaticamente. Um botão
"Remover capa customizada" (`POST /admin/artistas/{artist}/capa/remover`)
zera a flag e o cooldown, devolvendo o artista à busca automática na
próxima vez que uma música dele tocar.

### Sessões e logins do painel

Há um login e uma sessão só (cookie `sdm_session`) para o site, o chat e o
painel; `/conta` e `/admin/login` abrem a mesma sessão, e sair de um sai de
todos. O papel é lido do banco a cada pedido. A sessão dura 30 dias, renovados
com o uso, ou 8 horas em `/admin/login` sem "Manter conectado".
`/admin/logins` (permissão `logs:view`) lista as tentativas de login de quem tem
papel e todas as feitas em `/admin/login`, com IP e aparelho, dos últimos 180
dias (tabela `admin_logs`). O login aceita 10 tentativas por IP a cada 5 minutos.

### Contas dos ouvintes (`/conta`)

O login do site **é** a conta do chat (NickServ do Ergo, repositório
`somdomato/chat`). O site não guarda senha: confere e cadastra pela API HTTP
do Ergo (`api/internal/ergo`) e mantém só o avatar (tabela `members`, arquivos
em `$COVERS_DIR/avatares`). Quem já registrou o apelido no chat entra com a
mesma senha.

- **Chat:** ao carregar, o KiwiIRC e o gamja pedem `GET /conta/chat-token` e
  entram na conta com um token de 5 minutos. The Lounge não aceita esse token:
  nele, a pessoa entra com o apelido e a senha.
- **Avatar:** `GET /avatar/{apelido}` devolve a imagem (256x256) ou, para quem
  não tem uma, o avatar padrão definido em `/admin/avatares` (sem ele, um SVG com
  a inicial). Aceita JPEG, PNG, WebP, GIF e SVG; tudo
  vira JPEG, inclusive o SVG, que exige o `rsvg-convert` (`librsvg2-bin` no
  Debian/Ubuntu, `librsvg` no Arch). As trocas saem em `GET /avatar-eventos`
  (SSE), que o KiwiIRC escuta para atualizar a imagem na hora.
- **Moderação:** `/admin/avatares` (permissão `users:manage`) lista, troca e
  remove avatares, inclusive de quem só usa o chat por um cliente IRC.
- **Papéis no painel:** `/admin/usuarios` lista as contas (as que já entraram no
  site; as outras se adicionam pelo apelido, pois a API do Ergo não lista
  contas). Com papel acima de Ouvinte, o mesmo login abre o painel. Ninguém muda
  o próprio papel. Quem consegue trocar a senha de uma conta no chat (operadores)
  também consegue entrar no painel com ela.
- **Super admin inicial:** é o único que entra com e-mail (`SUPER_ADMIN_*`), o
  que também funciona com o chat fora do ar. Em `/conta` ele liga a sua conta do
  chat, confirmando a senha dela: as duas viram um usuário só, com o maior dos
  dois papéis, e qualquer uma das entradas serve.
- **Sessão:** trocar a senha no chat não encerra as sessões abertas; suspender a
  conta (`/msg NickServ SUSPEND ADD <conta>`) encerra a sessão, inclusive no
  painel, na próxima vez que o chat abrir. Para fechar o painel na hora, volte a
  pessoa para Ouvinte. Faça isso também antes de apagar a conta com
  `/msg NickServ ERASE`, que libera o apelido para outra pessoa.
- **Senha perdida:** não há e-mail de recuperação. Um operador do chat troca com
  `/msg NickServ PASSWD <conta> <senha>`.

Exige `ERGO_API_URL`, `ERGO_API_TOKEN` e `CHAT_JWT_SECRET`; sem elas o botão
"Entrar" não aparece. Em dev, suba também a stack do repositório `chat`
(`make deploy` lá) — `scripts/dev-env.sh` já aponta para ela. O chat embutido na
home é sempre o de produção; o de dev abre em `localhost:9080` (KiwiIRC) e
`localhost:9081` (gamja).

### Acessos e banimentos (`/admin/estatisticas`)

Duas tabelas paginadas, uma para o site e outra para a stream, mostram quem
está ou esteve lá: IP, navegador, sistema, região e agente (User-Agent). Ver
`api/internal/access`.

- **Site:** cada pageview e heartbeat estende uma sessão em `access_sessions`.
- **Nick:** o KiwiIRC e o gamja avisam `POST /track/nick` ao conectar e a cada
  troca de apelido, e o site o liga ao cookie do visitante (guarda os 10
  últimos). A busca aceita o nick. O valor vem do navegador e pode ser forjado:
  para confirmar, compare com o IP no log do Ergo. The Lounge não avisa.
- **Stream:** a API lê `/admin/listclients` do Icecast a cada 15s (exige
  `ICECAST_ADMIN_PASSWORD`). Conexões mais curtas que isso podem não aparecer.
  Como o Icecast 2.4 só enxerga o IP do Nginx, o Nginx acrescenta
  `sdm-ip=<IP>` ao User-Agent que repassa, e a API o lê de volta.
- **Região:** base MaxMind GeoLite2-City. Crie uma conta gratuita em
  <https://www.maxmind.com/en/geolite2/signup>, gere uma license key e
  preencha `MAXMIND_ACCOUNT_ID` e `MAXMIND_LICENSE_KEY` no `.env`. A API baixa
  a base em `GEOIP_DB_PATH` e a atualiza sozinha. Sem ela, a região fica em
  branco e os bans por região não têm efeito.
- **Banimentos** (permissão `bans:manage`: admin e super admin): por IP, faixa
  (CIDR ou `início-fim`), região (`BR`, `BR-SP`) ou agente (trecho do
  User-Agent, ex.: `AhrefsBot`), no site, na stream ou em
  ambos. O site responde 403. Na stream, o Nginx consulta a API antes de
  conectar, e a API derruba quem já está ouvindo, inclusive pela porta 8000.
  Se a API estiver fora do ar, a stream fica liberada. Um administrador logado
  nunca é bloqueado no site.
- **Tempo real:** a página recebe eventos SSE de `/admin/estatisticas/eventos`:
  o painel "Ao vivo", os acessos, os ouvintes e os banimentos se atualizam
  sozinhos. Os gráficos e totais do período não, porque cada recálculo pesa na
  VPS. Sem ninguém com a página aberta, nada é consultado.
- O histórico é apagado após 180 dias.

### Conectar os banimentos ao Nginx e à Cloudflare

O ban vale na hora na API e é enviado em seguida, sem cron nem deploy, às
camadas da frente:

```text
painel → API ─┬→ bans.txt → somdomato-bans → reload do Nginx
              └→ API da Cloudflare → regra de WAF
```

Remover um ban segue o mesmo caminho. Se uma camada falhar, a API continua
bloqueando e tenta de novo a cada 30s; a cada 5 minutos, ela confere se tudo
está em dia. A situação de cada camada aparece no quadro "Banimentos" de
`/admin/estatisticas`.

| Camada | IP, faixa e agente | País | Estado |
| ------ | ------------------ | ---- | ------ |
| API | sim | sim | sim |
| Nginx | sim | não (sem base GeoIP) | não |
| Cloudflare | sim | sim | não (exige plano Business) |

Um visitante com cookie de sessão passa pelo Nginx (no site) e pela
Cloudflare, e a API valida o cookie: é o que mantém o acesso do administrador.

#### Nginx

1. Publique a API: push na `main` (o GitHub Actions testa e faz o deploy).
2. Rode `make provision-tags TAGS=app,nginx`. Não há chave a preencher no `.env`.
3. Na VPS, confira:

   ```bash
   systemctl is-active somdomato-bans.path       # active
   cat /run/somdomato-bans/status.json           # "ok": true
   cat /etc/nginx/conf.d/somdomato-bans.conf     # bans em vigor (não edite)
   journalctl -u somdomato-bans                  # erros
   ```

A API grava só dados em `$APP_DIR/tmp/bans/bans.txt`. O serviço root
`somdomato-bans` valida a lista, gera a configuração, testa com `nginx -t` e
recarrega; se o Nginx recusar, a configuração anterior volta. A recarga não
derruba conexões abertas: quem derruba os ouvintes banidos é a API, inclusive na
porta 8000, que não passa pelo Nginx.

#### Cloudflare (opcional)

1. No painel da Cloudflare, crie um API token com a permissão `Zone:WAF:Edit`,
   só nesta zona. Não reutilize o `CLOUDFLARE_API_TOKEN` do certificado.
2. Copie o Zone ID da página inicial da zona e preencha o `.env` da raiz:

   ```bash
   CLOUDFLARE_WAF_TOKEN=<token>
   CLOUDFLARE_ZONE_ID=<zone id>
   ```

3. Ligue o **proxy** (nuvem laranja) nos registros DNS que quer proteger. Nos
   demais, a regra não tem efeito, e quem bloqueia são o Nginx e a API.
4. Rode `make provision-tags TAGS=app,nginx`. A tag `nginx` instala
   `/etc/nginx/snippets/somdomato-cloudflare.conf`, que recupera o IP real do
   visitante; sem ele, o Nginx veria só os IPs da Cloudflare.
5. Crie um ban e confira se a regra "Som do Mato: banimentos" apareceu entre as
   regras de WAF da zona.

A API mantém só essa regra e não toca nas outras. A expressão tem limite de 4096
caracteres: se não couber tudo, ficam os bans mais novos, e o painel avisa. Para
desligar, esvazie as duas chaves, provisione de novo e apague a regra na
Cloudflare, pois a API não a remove sozinha.

#### Testar

Crie um ban de agente `TesteBanSDM` para o site e rode, de fora da VPS:

```bash
curl -s -o /dev/null -w '%{http_code}\n' -A TesteBanSDM https://somdomato.com/   # 403
```

O 403 pode vir de qualquer camada. Para confirmar cada uma, use as verificações
acima. Depois, remova o ban: a resposta volta a 200.

## Produção

O `.env` na raiz é a única fonte de verdade para o provisionamento: contém
segredos (senhas e tokens) e topologia (domínio, usuário da aplicação, porta
SSH etc.). O Ansible o lê diretamente (`ansible/playbook.yml`) e usa os
valores para gerar o `.env` do binário Go e as configurações nativas do
Icecast2, Liquidsoap, Nginx e systemd. Nada de segredo fica hardcoded em
`ansible/*.yml`.

O mesmo arquivo também é usado pelo desenvolvimento local. Ao preparar outra
máquina, comece por `.env.example`, ajuste `MUSIC_PATH` para o catálogo local
e preencha **todos** os campos da seção “Provisionamento de produção” antes
de rodar Ansible. Nunca envie `.env` ao Git, e mantenha-o com permissão `600`.
Esta convenção privilegia um único arquivo legível pelo Make e pelo Ansible;
por isso ele não deve ser criptografado com Ansible Vault.

```bash
cp .env.example .env                           # se ainda não existir
chmod 600 .env
# preencha/revise os valores de produção em .env
cd ansible
ansible-galaxy install -r requirements.yml
ansible-playbook -i inventory.ini playbook.yml
```

O mesmo pode ser feito com `make provision` (tudo), `make provision-check`
(teste a seco) ou `make provision-tags TAGS=app,nginx` (só algumas partes).

#### Configuração de produção no `.env`

Edite somente o `.env` da raiz do projeto. Ele não é copiado para a VPS: o
Ansible lê os valores e gera `$APP_DIR/.env` só com o que a API usa. Não
edite o arquivo da VPS, pois o próximo provisionamento o sobrescreve.

| Chaves | Uso |
| ------ | --- |
| `POSTGRES_DB`, `POSTGRES_PASSWORD` | Só o Postgres local (Podman) |
| `POSTGRES_USER` | Usuário do banco nos dois ambientes |
| `PROD_POSTGRES_DB` | Banco de produção (padrão `somdomato`) |
| `PROD_POSTGRES_PASSWORD` | Senha de `POSTGRES_USER` em produção |
| `ICECAST_SOURCE_PASSWORD`, `ICECAST_RELAY_PASSWORD`, `ICECAST_ADMIN_PASSWORD`, `HARBOR_PASSWORD` | Senhas de streaming |
| `CLOUDFLARE_API_TOKEN` | Emissão do certificado (ver abaixo) |
| `CLOUDFLARE_WAF_TOKEN`, `CLOUDFLARE_ZONE_ID` | Opcionais: banimentos na Cloudflare |
| `ERGO_API_URL`, `ERGO_API_TOKEN`, `CHAT_JWT_SECRET` | Opcionais: contas dos ouvintes; os dois segredos são iguais aos do vault do repositório `chat` |

Gere uma senha diferente para cada chave com `openssl rand -hex 16`. O
playbook recusa valores vazios ou iguais aos do `.env.example`. Trocar as
senhas de streaming reinicia o Icecast e o Liquidsoap (a rádio cai por
instantes), e quem transmite ao vivo precisa da nova `HARBOR_PASSWORD`.

**O provisionamento não apaga o banco.** `PROD_POSTGRES_PASSWORD` altera só a
senha do usuário; tabelas e dados não mudam. A mesma senha vai para o `.env`
da API, depois de um teste de login. Se o nome do banco for diferente do que
a API já usa, o playbook para antes de alterar qualquer coisa; uma troca
intencional exige `-e permitir_troca_de_banco=true`.

Mesmo assim, faça um backup antes de provisionar e confira se ele é legível:

```bash
(umask 077; f=~/somdomato-$(date +%F-%H%M).sql.gz
ssh -p 2200 root@tyche 'cd / && runuser -u postgres -- pg_dump somdomato | gzip' > "$f"
gzip -t "$f" && zcat "$f" | tail -n 5 | grep -q 'dump complete' \
  && echo "backup ok: $f" || echo "BACKUP INCOMPLETO")
```

#### Certificados e Cloudflare

- `CLOUDFLARE_API_TOKEN` é um **API token** com `Zone:DNS:Edit`, não a API key
  global. O Ansible o grava em `/etc/letsencrypt/cloudflare.ini`, usado apenas
  para emitir o certificado de `DOMAIN` quando ele ainda não existe.
- Na VPS atual, a renovação usa outro arquivo, `/etc/cloudflare.ini`, com a API
  key. Não o apague: outros certificados do servidor também dependem dele. O
  arquivo usado por cada certificado está em `/etc/letsencrypt/renewal/*.conf`.

Isso provisiona o host (Postgres, Nginx, Icecast2, Liquidsoap, firewall,
TLS via Certbot) e cria o serviço systemd `somdomato-api`. É sempre um
passo manual e separado — `scripts/deploy.sh` e o workflow de deploy
assumem que o host já foi provisionado e nunca disparam o Ansible sozinhos.
Para publicar uma nova versão do binário:

```bash
./scripts/deploy.sh                     # usa nginx@tyche por padrão
HOST=root@outro-host ./scripts/deploy.sh # ou aponte para outro usuário/host
```

Enquanto a API reinicia, o Nginx mostra `errors/error.html`. O deploy não envia
esse arquivo: depois de alterá-lo, rode `make provision-tags TAGS=nginx`.

Só a porta 80/443 (Nginx) e 8000 (Icecast) ficam expostas publicamente — a
API Go e o Postgres escutam somente em `127.0.0.1`.

**Incidente 2026-12-23 (502 após `make provision`):** o playbook usava
`POSTGRES_DB` e `POSTGRES_PASSWORD`, que são de dev, e apontou a API para um
banco vazio. Produção agora usa `PROD_POSTGRES_DB` (padrão `somdomato`) e
`PROD_POSTGRES_PASSWORD`. O playbook para antes de alterar a VPS se o banco
mudar ou se houver segredos iguais aos do `.env.example`.

**Incidente 2026-08-23 (502 em produção):** a role `POSTGRES_USER` (`sdm`)
ficou sem nenhum `GRANT` nas tabelas do schema `public` — todas pertenciam à
role `somdomato` (drift de um provisionamento/migração manual anterior). O
binário falha ao checar `schema_migrations` no boot (`permission denied for
table schema_migrations`) e entra em crash-loop, o que o Nginx expõe como
502. Por isso o playbook agora tem uma tarefa idempotente de "self-heal" que
roda `GRANT ALL` (tabelas e sequences existentes) + `ALTER DEFAULT
PRIVILEGES` para `postgres_user` a cada `ansible-playbook` — ver tarefas
"Garantir privilégios..." na seção `# POSTGRESQL` de `ansible/playbook.yml`.
Rodar o playbook novamente corrige o drift sem precisar de SQL manual.

**Incidente 2026-11-17 (502 em produção):** os `GRANT`s acima não bastaram
para a migration `0011_auto_uploads` — `ALTER TABLE`/`CREATE INDEX` exigem
ser **dono** da tabela, e `uploads` ainda pertencia à role `somdomato`. A
migration falhou com `must be owner of table uploads`, deixou
`schema_migrations` como `dirty` (versão 11) e a API entrou em crash-loop. O
playbook agora também transfere para `postgres_user` a posse de todas as
tabelas, views e sequences do schema `public` (tarefa "Transferir para a
role da aplicação a posse dos objetos do schema public"). Se o banco já
estiver `dirty` por esse motivo, rode o playbook (`make provision-tags
TAGS=postgres`) e depois, no `psql`, `UPDATE schema_migrations SET version =
<versão anterior>, dirty = false;` antes de reiniciar `somdomato-api` —
confirme antes que nada da migration foi aplicado.

### Deploy contínuo (GitHub Actions)

`.github/workflows/deploy.yml` roda `make vet` + `make test` (com Postgres
de serviço) a cada push em `main` e, se passar, builda com `make build`
(o mesmo alvo usado localmente e por `scripts/deploy.sh`) e publica na VPS
— autenticando por usuário/senha (não por chave SSH). Configure em
Settings → Secrets and variables → Actions:

| Secret         | Descrição                                   |
| -------------- | -------------------------------------------- |
| `SSH_HOST`     | IP ou hostname da VPS                        |
| `SSH_USER`     | Usuário SSH (precisa poder rodar `systemctl`) |
| `SSH_PASS`     | Senha do usuário SSH                          |
| `SSH_PORT`     | Porta do SSH (opcional, default `22`)         |
| `PROJECT_PATH` | Caminho da app (opcional, default `/var/www/somdomato`) |

## Testes

```bash
export DATABASE_URL=postgres://sdm:sdm@localhost:5432/sdm_test?sslmode=disable
make test
```

Os testes de `internal/queue` são de integração (Postgres real) porque
exercitam as invariantes transacionais (índice único de `current`,
prioridade de pedidos, flush de `pending` órfã) — não fazem sentido
mockados. São pulados automaticamente se `DATABASE_URL` não estiver
setada.
