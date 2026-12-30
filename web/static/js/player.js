// Controla o <audio> da rádio: play/pause, volume e o indicador visual
// (barras animadas) — sem depender de framework algum.
// Este script fica dentro de #player-bar (hx-preserve). Com moveBefore, o
// htmx 2 guarda o #player-bar atual num "pantry", insere o da resposta (cujos
// <script> rodam de novo) e depois devolve o antigo — ou seja, a cada
// navegação via hx-boost este arquivo é reexecutado com o player antigo
// ainda no DOM. Sem esta guarda, o mesmo botão ganhava um listener de click
// extra por navegação: com dois, um clique chamava stop() e logo play(), e
// era impossível pausar. Guardamos o root vivo em window (em vez de um flag
// simples) para que, ao voltar de /admin — onde o player é recriado do
// zero — o novo root seja inicializado normalmente.
document.querySelectorAll("[data-player]").forEach((root) => {
	if (window.sdmPlayerRoot?.isConnected) return;
	window.sdmPlayerRoot = root;

	const audio = root.querySelector("[data-player-audio]");
	const toggle = root.querySelector("[data-player-toggle]");
	const reload = root.querySelector("[data-player-reload]");
	const iconPlay = root.querySelector("[data-icon-play]");
	const iconPause = root.querySelector("[data-icon-pause]");
	const iconLoading = root.querySelector("[data-icon-loading]");
	const message = root.querySelector("[data-player-message]");
	const bars = root.querySelector("[data-player-bars]");
	const volume = root.querySelector("[data-player-volume]");
	const muteToggle = root.querySelector("[data-player-mute-toggle]");
	const iconVolumeMuted = root.querySelector("[data-icon-volume-muted]");
	const iconVolumeLow = root.querySelector("[data-icon-volume-low]");
	const iconVolumeMedium = root.querySelector("[data-icon-volume-medium]");
	const iconVolumeHigh = root.querySelector("[data-icon-volume-high]");
	const nowPlaying = document.getElementById("now-playing");
	// streamURL/radioName são atualizados ao trocar de rádio (ver listener de
	// "change" do <select> no fim do arquivo) sem recriar este <audio> nem a
	// página — por isso ficam em variáveis, não em const.
	let streamURL = root.dataset.streamUrl;
	let radioName = root.dataset.radioName || "";
	const loadTimeoutMS = 10000;
	const volumeStorageKey = "sdm-volume";
	// Falhas de stream costumam ser blips passageiros (Icecast/Liquidsoap
	// reconectando, uma rajada de perda de pacote durante a navegação do
	// site) — nunca um problema permanente. Por isso tentamos reconectar
	// sozinhos algumas vezes, com backoff, antes de exibir qualquer erro
	// para quem só está navegando e nem tocou no player. No pior caso (falha
	// real do stream) isso adia a mensagem de erro em ~1 minuto — uma troca
	// aceitável para eliminar falsos positivos de blips passageiros.
	const maxRetries = 4;
	const retryDelayMS = (attempt) => Math.min(1000 * 2 ** (attempt - 1), 6000);
	let loadTimeout;
	let retryTimeout;
	let retryCount = 0;

	// O volume é salvo em localStorage para persistir entre sessões/recargas
	// do navegador (a troca de rádio em si não recria o <audio>, então não
	// precisa disso para sobreviver à troca de estação).
	const storedVolume = localStorage.getItem(volumeStorageKey);
	if (storedVolume !== null) {
		volume.value = storedVolume;
	}
	audio.volume = Number(volume.value);

	// Preenche a trilha do slider até o valor atual (ver .volume-range em
	// input.css) — o range nativo não tem "parte preenchida" estilizável no
	// Chrome/Safari.
	const paintVolume = () => volume.style.setProperty("--vol", `${Number(volume.value) * 100}%`);
	paintVolume();

	// Três estados possíveis: "idle" (parado), "loading" (conectando ou
	// rebufferizando) e "playing". O ícone de loading evita que o usuário
	// ache que a stream falhou enquanto a conexão inicial é estabelecida.
	const clearLoadTimeout = () => {
		window.clearTimeout(loadTimeout);
		loadTimeout = undefined;
	};

	const clearRetryTimeout = () => {
		window.clearTimeout(retryTimeout);
		retryTimeout = undefined;
	};

	const startLoadTimeout = () => {
		clearLoadTimeout();
		loadTimeout = window.setTimeout(handleStreamFailure, loadTimeoutMS);
	};

	const setMessage = (text) => {
		message.textContent = text;
		message.classList.toggle("hidden", !text);
	};

	const setState = (state) => {
		root.dataset.state = state;
		iconPlay.classList.toggle("hidden", state !== "idle");
		iconLoading.classList.toggle("hidden", state !== "loading");
		iconPause.classList.toggle("hidden", state !== "playing");
		toggle.setAttribute("aria-busy", String(state === "loading"));
		toggle.setAttribute(
			"aria-label",
			state === "playing" ? "Pausar" : state === "loading" ? "Carregando transmissão" : "Reproduzir",
		);
		bars?.classList.toggle("is-playing", state === "playing");

		if ("mediaSession" in navigator) {
			navigator.mediaSession.playbackState = state === "playing" ? "playing" : "paused";
		}
	};

	// Preenche a Media Session API com a capa/título/artista da música atual
	// e o nome da rádio, para que capa e nome apareçam na tela de bloqueio,
	// nos controles de mídia do notebook e na central multimídia do carro.
	const mimeTypeFor = (url) => {
		const ext = url.split(".").pop()?.toLowerCase().split(/[?#]/)[0];
		return { jpg: "image/jpeg", jpeg: "image/jpeg", png: "image/png", webp: "image/webp", gif: "image/gif" }[ext] || "";
	};

	// Usa as dimensões reais da imagem (img.naturalWidth/Height) em vez de um
	// tamanho fixo: declarar "512x512" para uma capa embutida de baixa
	// resolução faz o SO ampliar essa imagem pequena, deixando a arte
	// borrada na tela de bloqueio/central multimídia.
	const applyMediaSessionMetadata = (img, title, artist) => {
		const artwork = img?.src
			? [
					{
						src: img.src,
						...(img.naturalWidth && img.naturalHeight ? { sizes: `${img.naturalWidth}x${img.naturalHeight}` } : {}),
						type: mimeTypeFor(img.src),
					},
				]
			: [];

		navigator.mediaSession.metadata = new MediaMetadata({
			title,
			artist,
			album: radioName,
			artwork,
		});
	};

	const updateMediaSessionMetadata = () => {
		if (!("mediaSession" in navigator) || !nowPlaying) return;
		const img = nowPlaying.querySelector("img");
		const title = nowPlaying.querySelector("[data-now-title]")?.textContent.trim() || img?.alt || radioName || "Som do Mato";
		const artist = nowPlaying.querySelector("[data-now-artist]")?.textContent || radioName;

		if (img && img.src && !(img.complete && img.naturalWidth)) {
			img.addEventListener("load", () => applyMediaSessionMetadata(img, title, artist), { once: true });
			return;
		}

		applyMediaSessionMetadata(img, title, artist);
	};

	if ("mediaSession" in navigator) {
		updateMediaSessionMetadata();

		// O SSE substitui o innerHTML de #now-playing a cada troca de música;
		// observamos isso em vez de reagir só ao "play" para que a tela de
		// bloqueio/carro acompanhe a faixa mesmo com o áudio já tocando.
		if (nowPlaying) {
			new MutationObserver(updateMediaSessionMetadata).observe(nowPlaying, { childList: true, subtree: true });
		}

		navigator.mediaSession.setActionHandler("play", () => {
			if (audio.paused) play();
		});
		navigator.mediaSession.setActionHandler("pause", () => {
			stop();
			setMessage("");
			setState("idle");
		});
		navigator.mediaSession.setActionHandler("stop", () => {
			stop();
			setMessage("");
			setState("idle");
		});
	}

	const stop = () => {
		clearLoadTimeout();
		clearRetryTimeout();
		retryCount = 0;
		audio.pause();
		audio.removeAttribute("src");
		audio.load();
	};

	// Chamada em toda falha de stream (timeout de conexão, evento "error" do
	// <audio>). Quedas do Icecast/Liquidsoap e blips de rede durante a
	// navegação do site são passageiros — por isso reconectamos sozinhos
	// algumas vezes com backoff antes de exigir uma ação do usuário. Só
	// depois de esgotar as tentativas é que mostramos o erro vermelho.
	const handleStreamFailure = () => {
		clearLoadTimeout();
		audio.pause();
		audio.removeAttribute("src");
		audio.load();

		if (retryCount >= maxRetries) {
			clearRetryTimeout();
			retryCount = 0;
			setState("idle");
			setMessage("Não foi possível iniciar a rádio. Tente recarregar.");
			return;
		}

		retryCount += 1;
		setState("loading");
		retryTimeout = window.setTimeout(() => play({ isRetry: true }), retryDelayMS(retryCount));
	};

	const play = ({ silent, isRetry } = {}) => {
		clearLoadTimeout();
		clearRetryTimeout();
		if (!isRetry) retryCount = 0;
		setState("loading");
		setMessage("");
		// Sem query string: o Nginx já responde com Cache-Control: no-cache,
		// no-store para este proxy, e a URL precisa terminar em ".mp3" para
		// que o WebKit no iOS reconheça a stream como áudio (um "?ts=..."
		// no final quebra essa detecção).
		audio.src = streamURL;
		startLoadTimeout();
		audio.play().catch((err) => {
			// No mobile, retomar a reprodução automaticamente após trocar de
			// estação é bloqueado pela política de autoplay do navegador
			// (NotAllowedError) por não vir de um toque direto do usuário —
			// isso não é uma falha real da rádio, então não mostramos o erro
			// vermelho, só voltamos para "parado" e deixamos o usuário tocar.
			if (silent && err.name === "NotAllowedError") {
				stop();
				setState("idle");
				return;
			}
			handleStreamFailure();
		});
	};

	toggle.addEventListener("click", () => {
		if (audio.paused) {
			play();
		} else {
			stop();
			setMessage("");
			setState("idle");
		}
	});

	reload.addEventListener("click", () => {
		// Força uma nova conexão com o stream — útil quando o áudio trava.
		stop();
		play();
	});

	audio.addEventListener("waiting", () => {
		setState("loading");
		startLoadTimeout();
	});
	audio.addEventListener("playing", () => {
		clearLoadTimeout();
		// Reconectou: zera as tentativas. Sem isso cada blip numa sessão longa
		// somava às tentativas do anterior e, depois de alguns, o player
		// desistia com o erro vermelho mesmo com a rádio no ar.
		retryCount = 0;
		setMessage("");
		setState("playing");
	});
	// Uma stream ao vivo nunca "termina": "ended" significa que o Icecast
	// fechou a conexão (fonte reconectando, ouvinte derrubado por ficar para
	// trás). O navegador só pausa e, sem isso, o player ficava em silêncio
	// mostrando "tocando" até alguém clicar.
	audio.addEventListener("ended", () => {
		if (audio.src) handleStreamFailure();
	});

	// Cão de guarda: alguns navegadores (Safari/iOS e Chrome no Android,
	// principalmente ao trocar de rede) param de receber dados sem disparar
	// "waiting" nem "error" — o áudio congela com o ícone de pausa. Se o
	// currentTime não avança por STALL_MS com o player tocando, reconecta.
	// Compara o currentTime entre checagens (não o relógio do último
	// timeupdate) para não reconectar à toa quando o navegador congela os
	// timers da aba em segundo plano/tela bloqueada e retoma depois.
	const STALL_CHECK_MS = 3000;
	const STALL_MS = 9000;
	let lastCurrentTime = -1;
	let stalledFor = 0;
	const stallWatch = window.setInterval(() => {
		// Root recriado (ex.: voltando de /admin): este intervalo é do antigo.
		if (!root.isConnected) {
			window.clearInterval(stallWatch);
			return;
		}
		if (root.dataset.state !== "playing" || audio.paused || !audio.src) {
			lastCurrentTime = -1;
			stalledFor = 0;
			return;
		}
		if (audio.currentTime !== lastCurrentTime) {
			lastCurrentTime = audio.currentTime;
			stalledFor = 0;
			return;
		}
		stalledFor += STALL_CHECK_MS;
		if (stalledFor >= STALL_MS) {
			lastCurrentTime = -1;
			stalledFor = 0;
			handleStreamFailure();
		}
	}, STALL_CHECK_MS);
	audio.addEventListener("pause", () => {
		if (!audio.src) {
			setState("idle");
		}
	});
	audio.addEventListener("error", () => {
		// stop() remove o atributo src antes de chamar load(), o que também
		// dispara "error" — sem essa checagem, pausar a rádio às vezes mostra
		// a mensagem de falha mesmo sendo uma parada intencional.
		if (audio.src) {
			handleStreamFailure();
		}
	});

	// Quatro estágios de ícone: mudo, mínimo, médio e alto — o nível é
	// derivado do volume atual (não só de audio.muted), para que arrastar o
	// slider até perto de zero já pareça "mudo" visualmente.
	const volumeLevel = () => {
		if (audio.muted) return "muted";
		const v = Number(volume.value);
		if (v <= 0) return "muted";
		if (v <= 0.05) return "low";
		if (v <= 2 / 3) return "medium";
		return "high";
	};

	const updateVolumeIcon = () => {
		const level = volumeLevel();
		iconVolumeMuted?.classList.toggle("hidden", level !== "muted");
		iconVolumeLow?.classList.toggle("hidden", level !== "low");
		iconVolumeMedium?.classList.toggle("hidden", level !== "medium");
		iconVolumeHigh?.classList.toggle("hidden", level !== "high");
		const muted = level === "muted";
		muteToggle?.setAttribute("aria-label", muted ? "Ativar som" : "Silenciar");
		muteToggle?.setAttribute("title", muted ? "Ativar som" : "Silenciar");
	};

	const setMuted = (muted) => {
		audio.muted = muted;
		updateVolumeIcon();
	};

	updateVolumeIcon();

	volume.addEventListener("input", () => {
		audio.volume = Number(volume.value);
		localStorage.setItem(volumeStorageKey, volume.value);
		paintVolume();
		if (audio.muted && Number(volume.value) > 0) audio.muted = false;
		updateVolumeIcon();
		// Avisa o slider de volume da prévia (página da música) na hora.
		window.dispatchEvent(new CustomEvent("sdm:volume", { detail: { volume: Number(volume.value), source: "radio" } }));
	});

	// Volume alterado fora deste player: pelo slider da prévia (evento
	// sdm:volume, mesma aba) ou em outra aba (evento "storage"). O volume é
	// um só para o site todo.
	const syncVolume = (value) => {
		if (!root.isConnected) return;
		const v = Number(value);
		if (value === null || !Number.isFinite(v)) return;
		volume.value = String(Math.min(Math.max(v, 0), 1));
		audio.volume = Number(volume.value);
		if (audio.muted && audio.volume > 0) audio.muted = false;
		paintVolume();
		updateVolumeIcon();
	};
	window.addEventListener("sdm:volume", (event) => {
		if (event.detail?.source !== "radio") syncVolume(event.detail?.volume);
	});
	window.addEventListener("storage", (event) => {
		if (event.key === volumeStorageKey) syncVolume(event.newValue);
	});

	muteToggle?.addEventListener("click", () => {
		setMuted(!audio.muted);
	});

	// Disparado pelo listener de "change" do GenreSwitcher (abaixo) depois que
	// ele atualiza data-stream-url/data-radio-name deste root. Escolher uma
	// rádio é um pedido explícito para ouvi-la: reinicia o stream se já
	// estava tocando e começa a tocar se estava parado. "silent" evita o erro
	// vermelho caso o navegador bloqueie o autoplay (volta para "parado").
	// Pedido para a rádio entrar sozinha (fim da prévia ou da playlist, ver
	// song-preview.js e playlists.js). "silent": se o navegador bloquear o
	// autoplay, só volta para "parado", sem a mensagem de erro.
	root.addEventListener("sdm:radio-play", () => {
		if (audio.paused) play({ silent: true });
	});

		root.addEventListener("sdm:genre-changed", () => {
		streamURL = root.dataset.streamUrl;
		radioName = root.dataset.radioName || "";
		stop();
		play({ silent: true });
	});
});

// Listeners delegados em document: instalados uma única vez por página,
// mesmo que este script seja reexecutado (ver guarda no topo do arquivo).
if (!window.sdmPlayerDocumentListeners) {
window.sdmPlayerDocumentListeners = true;

// #now-playing assina song-changed de todas as rádios (ver PlayerBar em
// player.templ); só deixa passar o da rádio selecionada agora.
document.addEventListener("htmx:sseBeforeMessage", (event) => {
	const nowPlaying = document.getElementById("now-playing");
	if (event.target !== nowPlaying) return;
	if (event.detail.type !== `song-changed-${nowPlaying.dataset.genre}`) {
		event.preventDefault();
	}
});

// Troca de rádio: o <select> (GenreSwitcher) já dispara um hx-get que troca
// só #main-content (últimas/próximas/top 10) — aqui atualizamos o header
// (stream do player + capa/faixa atual) sem tocar no <audio> nem recarregar
// a página, então a reprodução não é interrompida pela troca em si.
document.addEventListener("change", (event) => {
	const select = event.target.closest("[data-genre-select]");
	if (!select) return;

	const opt = select.selectedOptions[0];
	if (!opt) return;

	const playerRoot = document.querySelector("[data-player]");
	if (playerRoot) {
		playerRoot.dataset.streamUrl = opt.dataset.streamUrl || "";
		playerRoot.dataset.radioName = opt.dataset.radioName || "";
		playerRoot.dispatchEvent(new CustomEvent("sdm:genre-changed"));
	}

	// O botão de compartilhar guarda o gênero atual em data-genre — sem
	// atualizar aqui, o link/texto compartilhado continuaria apontando para
	// a rádio de quando a página carregou, não para a que está tocando.
	const shareRoot = document.querySelector("[data-share]");
	if (shareRoot) shareRoot.dataset.genre = select.value;

	const nowPlaying = document.getElementById("now-playing");
	if (!nowPlaying) return;

	// Passa a aceitar só o song-changed da nova rádio (ver filtro abaixo).
	nowPlaying.dataset.genre = select.value;
	refreshNowPlaying();
});

// Ressincroniza #now-playing com /api/now-playing. O SSE só entrega trocas
// de faixa enquanto a conexão está aberta: um song-changed emitido durante
// uma queda (rede móvel, aba em segundo plano, deploy da API) se perdia e
// o card ficava na música anterior até a troca seguinte.
// Resolve para true se o servidor respondeu (o app avisa quando falha).
function refreshNowPlaying() {
	const nowPlaying = document.getElementById("now-playing");
	if (!nowPlaying) return Promise.resolve(false);
	const genre = nowPlaying.dataset.genre;

	return fetch(`/api/now-playing?genre=${encodeURIComponent(genre)}`)
		.then((res) => (res.ok ? res.json() : null))
		.then((data) => {
			// Ignora a resposta se o usuário já trocou de rádio de novo.
			if (!data) return false;
			if (nowPlaying.dataset.genre !== genre) return true;
			const escape = (text) =>
				String(text ?? "").replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" })[c]);
			// Espelha components.NowPlayingCard (ver player.templ) — inclui os
			// links para as páginas do artista/música e o gatilho/painel de
			// curtir-descurtir (song-vote.js), para que continuem funcionando
			// depois de trocar de rádio pelo <select>.
			const now = data.now;
			// Já é a música exibida: não recria o card (fecharia o painel de
			// votos aberto e piscaria a capa à toa).
			const shownID = nowPlaying.querySelector("[data-song-cover]")?.dataset.songId;
			if (now.id && String(now.id) === shownID) return true;
			// Só caminhos internos (/artistas/..., /musicas/...) viram link.
			const internal = (url) => (typeof url === "string" && url.startsWith("/") && !url.startsWith("//") ? url : "");
			const artistUrl = now.id ? internal(now.artistUrl) : "";
			const songUrl = artistUrl ? internal(now.songUrl) : "";
			const textClass = "max-w-[11rem] truncate sm:max-w-[12rem] lg:max-w-[16rem]";
			const cover = artistUrl
				? `<a href="${escape(artistUrl)}" data-song-cover-trigger aria-label="Ver página de ${escape(now.artist)}" class="block rounded-xl focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-brand-400">
						<img src="${escape(now.cover)}" alt="${escape(now.artist)}" decoding="async" class="cover-img h-12 w-12 cursor-pointer rounded-xl object-cover shadow-md shadow-black/30 ring-1 ring-white/10 transition hover:ring-brand-500/60 sm:h-11 sm:w-11"/>
					</a>
					<div data-song-panel class="pointer-events-none absolute left-0 top-full z-50 mt-2 w-72 max-w-[calc(100vw-3rem)] origin-top-left scale-95 rounded-2xl border border-white/10 bg-surface-raised p-4 text-neutral-100 opacity-0 shadow-2xl shadow-black/40 transition duration-150 [&.is-open]:pointer-events-auto [&.is-open]:scale-100 [&.is-open]:opacity-100">
						<div class="flex items-start gap-3">
							<img src="${escape(now.cover)}" alt="${escape(now.title)}" decoding="async" class="cover-img h-[4.5rem] w-[4.5rem] shrink-0 rounded-lg object-cover shadow-sm ring-1 ring-white/10"/>
							<div class="min-w-0 pt-0.5 leading-tight">
								<p class="truncate text-[0.9375rem] font-semibold">${escape(now.title)}</p>
								<p class="mt-0.5 truncate text-[0.8125rem] text-neutral-400">${escape(now.artist)}</p>
							</div>
						</div>
						<div class="mt-3" data-song-weight>
							<div class="mb-1.5 flex items-center justify-between gap-2 text-[11px]">
								<span class="font-semibold uppercase tracking-wider text-neutral-400">Peso</span>
								<span data-song-weight-label class="truncate font-semibold text-brand-300">—</span>
							</div>
							<ol class="song-weight" aria-hidden="true">${[
								["ultraleve", "Ultra-leve"],
								["leve", "Leve"],
								["normal", "Normal"],
								["pesado", "Pesado"],
								["ultrapesada", "Ultra-pesado"],
							]
								.map(
									([weight, name]) =>
										`<li data-weight="${weight}"><span class="song-weight-track"><span class="song-weight-bar"></span></span><span class="song-weight-name">${name}</span></li>`,
								)
								.join("")}</ol>
						</div>
						<div class="mt-3 flex items-center gap-2">
							<button type="button" data-song-vote-like data-song-id="${escape(now.id)}" aria-pressed="false" aria-label="Curtir música" class="flex flex-1 items-center justify-center gap-1.5 rounded-lg bg-white/5 px-3 py-2 text-xs font-medium text-neutral-300 transition hover:bg-white/10 active:scale-95 aria-pressed:bg-brand-500/20 aria-pressed:text-brand-400 aria-pressed:ring-1 aria-pressed:ring-brand-500/40">
								<svg class="h-3.5 w-3.5 shrink-0" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M7 10v12"></path><path d="M15 5.88 14 10h5.83a2 2 0 0 1 1.92 2.56l-2.33 8A2 2 0 0 1 17.5 22H4a2 2 0 0 1-2-2v-8a2 2 0 0 1 2-2h2.76a2 2 0 0 0 1.79-1.11L12 2a3.13 3.13 0 0 1 3 3.88Z"></path></svg>
								<span data-song-like-count>—</span>
							</button>
							<button type="button" data-song-vote-dislike data-song-id="${escape(now.id)}" aria-pressed="false" aria-label="Descurtir música" class="flex flex-1 items-center justify-center gap-1.5 rounded-lg bg-white/5 px-3 py-2 text-xs font-medium text-neutral-300 transition hover:bg-white/10 active:scale-95 aria-pressed:bg-red-500/15 aria-pressed:text-red-400 aria-pressed:ring-1 aria-pressed:ring-red-500/40">
								<svg class="h-3.5 w-3.5 shrink-0" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M17 14V2"></path><path d="M9 18.12 10 14H4.17a2 2 0 0 1-1.92-2.56l2.33-8A2 2 0 0 1 6.5 2H20a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2h-2.76a2 2 0 0 0-1.79 1.11L12 22a3.13 3.13 0 0 1-3-3.88Z"></path></svg>
								<span data-song-dislike-count>—</span>
							</button>
						</div>
						${
							songUrl
								? `<div class="mt-2 grid grid-cols-2 gap-2">
									<a href="${escape(songUrl)}" class="truncate rounded-lg bg-white/5 px-3 py-1.5 text-center text-xs font-medium text-neutral-200 transition hover:bg-white/10 active:scale-95">Ver música</a>
									<a href="${escape(artistUrl)}" class="truncate rounded-lg bg-white/5 px-3 py-1.5 text-center text-xs font-medium text-neutral-200 transition hover:bg-white/10 active:scale-95">Ver artista</a>
								</div>`
								: ""
						}
					</div>`
				: `<img src="${escape(now.cover)}" alt="${escape(now.title)}" decoding="async" class="cover-img h-12 w-12 rounded-xl object-cover shadow-md shadow-black/30 ring-1 ring-white/10 sm:h-11 sm:w-11"/>`;
			const texts = songUrl
				? `<a href="${escape(songUrl)}" data-now-title title="Ver página de ${escape(now.title)}" class="block ${textClass} text-sm font-semibold text-neutral-50 transition hover:text-brand-300 hover:underline decoration-brand-400/50 underline-offset-2">${escape(now.title)}</a>
					<a href="${escape(artistUrl)}" data-now-artist title="Ver página de ${escape(now.artist)}" class="block ${textClass} text-xs text-neutral-400 transition hover:text-neutral-200 hover:underline underline-offset-2">${escape(now.artist)}</a>`
				: `<p data-now-title class="${textClass} text-sm font-semibold text-neutral-50">${escape(now.title)}</p>
					<p data-now-artist class="${textClass} text-xs text-neutral-400">${escape(now.artist)}</p>`;
			nowPlaying.innerHTML = `
				<div class="relative h-12 w-12 shrink-0 sm:h-11 sm:w-11" data-song-cover data-song-id="${escape(now.id)}">${cover}</div>
				<div class="min-w-0 leading-tight">
					${texts}
				</div>`;
			// Os links novos ficam dentro do <header hx-boost>, mas criados via
			// innerHTML o htmx só os "vê" depois de processá-los (só os links:
			// reprocessar o próprio #now-playing mexeria no sse-swap dele).
			nowPlaying.querySelectorAll("a[href]").forEach((a) => window.htmx?.process(a));
			return true;
		})
		.catch(() => false);
}
window.sdmRefreshNowPlaying = refreshNowPlaying;

// htmx:sseOpen dispara a cada (re)conexão do EventSource. Ressincroniza
// inclusive na primeira: o HTML inicial nem sempre é novo — ao restaurar ou
// reabrir uma aba (ou voltar no histórico) o navegador reusa a página
// guardada, sem ir ao servidor, e o card mostrava a música de minutos atrás
// até a próxima troca de faixa. Só o sse-connect do player importa aqui (a
// home tem a própria conexão para as listas).
document.addEventListener("htmx:sseOpen", (event) => {
	const nowPlaying = document.getElementById("now-playing");
	if (!nowPlaying || !event.target.contains(nowPlaying)) return;
	refreshNowPlaying();
});

// Página devolvida pelo bfcache: o DOM é o de quando ela foi deixada.
window.addEventListener("pageshow", (event) => {
	if (event.persisted) refreshNowPlaying();
});

// Navegadores móveis congelam abas em segundo plano: o EventSource pode
// parecer aberto mas ter perdido eventos. Ao voltar, confere a faixa.
document.addEventListener("visibilitychange", () => {
	if (document.visibilityState === "visible") refreshNowPlaying();
});
}
