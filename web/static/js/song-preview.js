// Prévia de músicas do catálogo, independente da rádio: os botões de play de
// /artistas/{artista} e da página da música tocam o arquivo da faixa
// (/music/file/{id}) num <audio> próprio, fora do DOM.
//
// Marcação (ver components/preview.templ):
//   [data-preview="<id>"]    container de uma faixa; recebe data-preview-state
//                            = idle | loading | playing | paused
//     data-preview-src / -title / -artist / -cover
//     [data-preview-toggle]  botão play/pausa
//     [data-preview-seek]    <input type=range> de 0 a 1000 (opcional)
//     [data-preview-current] / [data-preview-duration]  tempos (opcional)
//   [data-preview-volume]    <input type=range> de 0 a 1 (opcional, fora de
//                            qualquer container): volume compartilhado com a
//                            rádio, sincronizado nos dois sentidos
//   [data-preview-shuffle]   liga/desliga o aleatório (página do artista)
//   [data-preview-repeat]    repetição: "list" alterna desligado → lista → uma;
//                            "one" (página da música) só liga/desliga a faixa
//   O progresso vai em --pv-progress (0..1) no próprio container.
//
// Um único <audio> para o site todo: tocar outra faixa troca a fonte. Tocar a
// prévia pausa a rádio, e dar play na rádio (ou em qualquer outro <audio>)
// pausa a prévia — nunca há dois áudios ao mesmo tempo. Quando a prévia
// termina (ou a lista do "Ouvir tudo" acaba), a rádio que ela pausou volta
// a tocar sozinha.
//
// Este script vem dentro do <main> das páginas que têm prévia, então roda de
// novo a cada navegação via hx-boost: a guarda abaixo só ressincroniza a UI
// nova com o áudio que já existe.
(() => {
	if (window.sdmPreview) {
		window.sdmPreview.sync();
		return;
	}

	const audio = new Audio();
	audio.preload = "none";
	const volumeStorageKey = "sdm-volume"; // mesmo volume do player da rádio
	let currentId = null;
	let state = "idle";
	let seeking = false;
	// resumeRadio: a prévia pausou a rádio, que volta a tocar sozinha quando
	// a prévia termina. listMode: tocando a lista inteira ("Ouvir tudo" da
	// página do artista), que segue para a próxima faixa antes de voltar.
	let resumeRadio = false;
	let listMode = false;
	let savedMetadata = null;

	// Aleatório e repetição, lembrados entre visitas. played guarda as faixas
	// já ouvidas na rodada atual, para o aleatório não repetir nenhuma antes
	// de passar por todas.
	const modesKey = "sdm-preview-modes";
	const modes = { shuffle: false, repeat: "off" }; // repeat: off | all | one
	const played = new Set();
	const loadModes = () => {
		try {
			const raw = JSON.parse(localStorage.getItem(modesKey) || "null");
			modes.shuffle = raw?.shuffle === true;
			modes.repeat = ["off", "all", "one"].includes(raw?.repeat) ? raw.repeat : "off";
		} catch {}
	};
	const saveModes = () => {
		try {
			localStorage.setItem(modesKey, JSON.stringify(modes));
		} catch {}
	};
	loadModes();

	const paintModes = () => {
		document.querySelectorAll("[data-preview-shuffle]").forEach((b) => {
			b.setAttribute("aria-pressed", String(modes.shuffle));
			b.title = modes.shuffle ? "Aleatório: ligado" : "Aleatório: desligado";
		});
		document.querySelectorAll("[data-preview-repeat]").forEach((b) => {
			// Na página da música não há lista: "repetir tudo" conta como desligado.
			const mode = b.dataset.previewRepeat === "one" && modes.repeat === "all" ? "off" : modes.repeat;
			const text = { off: "Repetir: desligado", all: "Repetir: todas", one: "Repetir: esta música" }[mode];
			b.dataset.repeat = mode;
			b.setAttribute("aria-pressed", String(mode !== "off"));
			b.setAttribute("aria-label", text);
			b.title = text;
		});
	};

	const pickRandom = (items) => items[Math.floor(Math.random() * items.length)];

	// Próxima faixa da lista depois de id, ou null se a lista acabou.
	const nextInList = (items, id) => {
		const i = items.findIndex((el) => el.dataset.preview === id);
		if (i < 0) return null;
		if (!modes.shuffle) return items[i + 1] || (modes.repeat === "all" ? items[0] : null);
		const left = items.filter((el) => !played.has(el.dataset.preview));
		if (left.length) return pickRandom(left);
		if (modes.repeat !== "all") return null;
		// Nova rodada, sem emendar a mesma faixa duas vezes.
		played.clear();
		return pickRandom(items.length > 1 ? items.filter((el) => el.dataset.preview !== id) : items);
	};

	const storedVolume = () => {
		const raw = localStorage.getItem(volumeStorageKey);
		const v = Number(raw);
		return raw !== null && Number.isFinite(v) ? Math.min(Math.max(v, 0), 1) : 0.8;
	};

	// Aplica o volume ao <audio> e aos sliders da página (o preenchimento
	// usa --vol, como o .volume-range do player da rádio). skip é o slider que
	// está sendo arrastado, para não brigar com o dedo/mouse.
	const applyVolume = (v = storedVolume(), skip = null) => {
		audio.volume = v;
		document.querySelectorAll("[data-preview-volume]").forEach((input) => {
			if (input !== skip) input.value = String(v);
			input.style.setProperty("--vol", `${v * 100}%`);
		});
	};

	const formatTime = (s) => {
		if (!Number.isFinite(s) || s < 0) return "0:00";
		const m = Math.floor(s / 60);
		const sec = Math.floor(s % 60);
		return `${m}:${String(sec).padStart(2, "0")}`;
	};

	const containers = (id) => (id == null ? [] : document.querySelectorAll(`[data-preview="${CSS.escape(String(id))}"]`));

	const label = (el, playing) => {
		const title = el.dataset.previewTitle || "música";
		return playing ? `Pausar ${title}` : `Ouvir ${title}`;
	};

	const paintProgress = () => {
		const duration = audio.duration;
		const ratio = Number.isFinite(duration) && duration > 0 ? audio.currentTime / duration : 0;
		containers(currentId).forEach((el) => {
			el.style.setProperty("--pv-progress", String(ratio));
			el.querySelectorAll("[data-preview-seek]").forEach((seek) => {
				if (!seeking) seek.value = String(Math.round(ratio * 1000));
				seek.disabled = !(Number.isFinite(duration) && duration > 0);
			});
			el.querySelectorAll("[data-preview-current]").forEach((t) => (t.textContent = formatTime(audio.currentTime)));
			el.querySelectorAll("[data-preview-duration]").forEach((t) => {
				if (Number.isFinite(duration)) t.textContent = formatTime(duration);
			});
		});
	};

	const resetContainer = (el) => {
		el.dataset.previewState = "idle";
		el.style.setProperty("--pv-progress", "0");
		el.querySelectorAll("[data-preview-toggle]").forEach((b) => {
			b.setAttribute("aria-label", label(el, false));
			b.setAttribute("aria-pressed", "false");
		});
		el.querySelectorAll("[data-preview-seek]").forEach((seek) => {
			seek.value = "0";
			seek.disabled = true;
		});
		el.querySelectorAll("[data-preview-current]").forEach((t) => (t.textContent = "0:00"));
	};

	// Repinta todos os containers da página: o da faixa atual com o estado
	// do áudio, os demais como parados.
	const sync = () => {
		document.querySelectorAll("[data-preview]").forEach((el) => {
			if (el.dataset.preview !== String(currentId)) {
				if (el.dataset.previewState !== "idle") resetContainer(el);
				return;
			}
			el.dataset.previewState = state;
			el.querySelectorAll("[data-preview-toggle]").forEach((b) => {
				const playing = state === "playing" || state === "loading";
				b.setAttribute("aria-label", label(el, playing));
				b.setAttribute("aria-pressed", String(playing));
			});
		});
		paintProgress();
		paintModes();
		applyVolume();
	};

	const setState = (next) => {
		state = next;
		sync();
		if ("mediaSession" in navigator && currentId != null) {
			navigator.mediaSession.playbackState = next === "playing" ? "playing" : "paused";
		}
	};

	// Pausa a rádio (se estiver tocando/carregando) clicando no próprio botão
	// do player — assim o player.js mantém seu estado e ícones coerentes.
	const pauseRadio = () => {
		const root = window.sdmPlayerRoot;
		if (root?.isConnected && root.dataset.state && root.dataset.state !== "idle") {
			resumeRadio = true;
			root.querySelector("[data-player-toggle]")?.click();
		}
	};

	// Volta a tocar a rádio (pelo botão do player, como em pauseRadio) se
	// foi a prévia que a pausou.
	const restoreRadio = () => {
		if (!resumeRadio) return;
		resumeRadio = false;
		const root = window.sdmPlayerRoot;
		if (root?.isConnected && root.dataset.state === "idle") {
			root.querySelector("[data-player-toggle]")?.click();
		}
	};

	const setMediaSession = (el) => {
		if (!("mediaSession" in navigator) || !window.MediaMetadata) return;
		if (savedMetadata === null) savedMetadata = navigator.mediaSession.metadata || undefined;
		const cover = el.dataset.previewCover;
		navigator.mediaSession.metadata = new MediaMetadata({
			title: el.dataset.previewTitle || "",
			artist: el.dataset.previewArtist || "",
			album: "Som do Mato",
			artwork: cover ? [{ src: new URL(cover, location.href).href }] : [],
		});
	};

	const restoreMediaSession = () => {
		if (!("mediaSession" in navigator) || savedMetadata === null) return;
		navigator.mediaSession.metadata = savedMetadata || null;
		savedMetadata = null;
	};

	const stop = () => {
		audio.pause();
		audio.removeAttribute("src");
		audio.load();
		const prev = currentId;
		currentId = null;
		state = "idle";
		containers(prev).forEach(resetContainer);
		restoreMediaSession();
	};

	// auto: avanço automático da lista (mantém a rodada do aleatório).
	const play = (el, { list = false, auto = false } = {}) => {
		const id = el.dataset.preview;
		// Retomar a mesma faixa mantém o modo; trocar de faixa adota o novo.
		if (list || id !== String(currentId)) listMode = list;
		if (id !== String(currentId)) {
			stop();
			currentId = id;
			if (!auto) played.clear();
			played.add(id);
			audio.src = el.dataset.previewSrc;
			setMediaSession(el);
		}
		applyVolume();
		// Avisa a playlist (playlists.js), que pausa e — se tinha sido ela a
		// pausar a rádio — passa para cá a tarefa de devolver a rádio no fim.
		const handover = { resumeRadio: false };
		window.dispatchEvent(new CustomEvent("sdm:preview-play", { detail: handover }));
		if (handover.resumeRadio) resumeRadio = true;
		pauseRadio();
		setState("loading");
		audio.play().catch((err) => {
			if (err.name === "AbortError") return; // trocou de faixa no meio
			setState(audio.currentTime > 0 ? "paused" : "idle");
		});
	};

	const toggle = (el) => {
		if (el.dataset.preview === String(currentId) && !audio.paused) {
			audio.pause();
		} else {
			play(el);
		}
	};

	audio.addEventListener("waiting", () => setState("loading"));
	audio.addEventListener("playing", () => setState("playing"));
	audio.addEventListener("pause", () => {
		if (currentId != null && audio.src) setState("paused");
	});
	audio.addEventListener("timeupdate", paintProgress);
	audio.addEventListener("durationchange", paintProgress);
	audio.addEventListener("loadedmetadata", paintProgress);
	audio.addEventListener("ended", () => {
		if (modes.repeat === "one" && currentId != null) {
			const el = containers(currentId)[0];
			if (el) {
				audio.currentTime = 0;
				play(el, { list: listMode });
				return;
			}
		}
		const prev = currentId;
		const wasMain = !listMode && prev != null && document.querySelector(`[data-preview-main][data-preview="${CSS.escape(String(prev))}"]`);
		stop();
		// No "Ouvir tudo" da página do artista, segue para a próxima faixa
		// da lista (como um álbum); no fim dela, ou ao terminar uma faixa
		// tocada sozinha, volta para a rádio. Aleatório ou "repetir todas"
		// ligados também seguem a lista, mesmo começando por uma faixa avulsa.
		const list = listMode || modes.shuffle || modes.repeat === "all" ? document.querySelector("[data-preview-autonext]") : null;
		if (list && prev != null) {
			const items = [...list.querySelectorAll("[data-preview]")];
			const following = nextInList(items, prev);
			if (following) {
				play(following, { list: true, auto: true });
				return;
			}
		}
		listMode = false;
		// A faixa principal da página da música terminou: a rádio entra em
		// seguida mesmo que não estivesse tocando antes (quem chegou por um
		// link compartilhado continua ouvindo a Som do Mato).
		if (wasMain && !resumeRadio) {
			const root = window.sdmPlayerRoot;
			if (root?.isConnected && (root.dataset.state || "idle") === "idle") root.dispatchEvent(new CustomEvent("sdm:radio-play"));
		} else {
			restoreRadio();
		}
		// No celular a página da música esconde o player da rádio: em vez de
		// deixar a rádio tocando "escondida", leva o usuário para o início
		// (player completo) e guarda o caminho de volta para a música.
		if (wasMain) goHomeFromSong(wasMain);
	});

	// ── Volta para o início ao fim da música (celular) ──
	// A navegação usa o link "Início" do header (hx-boost), então o
	// #player-bar (hx-preserve) e o áudio da rádio sobrevivem, e a página da
	// música fica no histórico: o "voltar" do navegador retorna a ela. Além
	// disso, um cartão no topo do início oferece o mesmo retorno.
	const returnKey = "sdm-song-return";
	const mobileQuery = window.matchMedia("(max-width: 767px)");

	const readReturn = () => {
		try {
			const info = JSON.parse(sessionStorage.getItem(returnKey) || "null");
			return info && typeof info.path === "string" && info.path.startsWith("/") ? info : null;
		} catch {
			return null;
		}
	};
	const clearReturn = () => {
		try {
			sessionStorage.removeItem(returnKey);
		} catch {}
	};

	function goHomeFromSong(main) {
		if (!mobileQuery.matches || !document.querySelector("[data-song-mobile]")) return;
		const home = document.querySelector('#site-header a[href="/"]');
		if (!home) return; // sem boost, ir para "/" recarregaria e cortaria a rádio
		try {
			sessionStorage.setItem(
				returnKey,
				JSON.stringify({
					path: location.pathname + location.search,
					title: main.dataset.previewTitle || "",
					artist: main.dataset.previewArtist || "",
					cover: main.dataset.previewCover || "",
				}),
			);
		} catch {}
		home.click();
	}

	const escapeHTML = (s) =>
		String(s).replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" })[c]);

	// Mostra (ou tira) o cartão "Voltar para a música" conforme a página. O
	// snapshot do histórico do htmx pode trazer um cartão antigo, por isso
	// sempre removemos os existentes antes de decidir.
	const paintReturnCard = () => {
		document.querySelectorAll("[data-song-return]").forEach((el) => el.remove());
		const info = readReturn();
		if (!info) return;
		// Chegou de volta à música (pelo cartão ou pelo "voltar"): missão cumprida.
		if (location.pathname + location.search === info.path) {
			clearReturn();
			return;
		}
		if (location.pathname !== "/") return;
		const main = document.getElementById("main-content");
		if (!main) return;
		const card = document.createElement("div");
		card.dataset.songReturn = "";
		card.className = "song-return";
		const cover = info.cover ? `<span class="cover song-return-cover"><img src="${escapeHTML(info.cover)}" alt="" decoding="async"></span>` : "";
		card.innerHTML = `
			<a href="${escapeHTML(info.path)}" hx-boost="true" class="song-return-link" data-song-return-link>
				<svg class="song-return-back" viewBox="0 0 20 20" fill="currentColor" aria-hidden="true"><path fill-rule="evenodd" d="M12.79 5.23a.75.75 0 0 1-.02 1.06L8.83 10l3.94 3.71a.75.75 0 1 1-1.04 1.08l-4.5-4.25a.75.75 0 0 1 0-1.08l4.5-4.25a.75.75 0 0 1 1.06.02Z" clip-rule="evenodd"/></svg>
				${cover}
				<span class="song-return-text">
					<span class="song-return-label">Voltar para a música</span>
					<span class="song-return-title">${escapeHTML(info.title)}${info.artist ? ` · ${escapeHTML(info.artist)}` : ""}</span>
				</span>
			</a>
			<button type="button" class="song-return-close" data-song-return-close aria-label="Dispensar">
				<svg viewBox="0 0 20 20" fill="currentColor" aria-hidden="true"><path d="M6.28 5.22a.75.75 0 0 0-1.06 1.06L8.94 10l-3.72 3.72a.75.75 0 1 0 1.06 1.06L10 11.06l3.72 3.72a.75.75 0 1 0 1.06-1.06L11.06 10l3.72-3.72a.75.75 0 0 0-1.06-1.06L10 8.94 6.28 5.22Z"/></svg>
			</button>`;
		main.prepend(card);
		window.htmx?.process(card);
	};

	document.addEventListener("click", (event) => {
		if (event.target.closest("[data-song-return-close]")) {
			clearReturn();
			event.target.closest("[data-song-return]")?.remove();
		}
	});
	audio.addEventListener("error", () => {
		if (!audio.src || currentId == null) return;
		const prev = currentId;
		stop();
		listMode = false;
		restoreRadio(); // a prévia falhou: não deixa o site em silêncio
		containers(prev).forEach((el) => {
			el.dataset.previewError = "true";
			window.setTimeout(() => delete el.dataset.previewError, 2500);
		});
	});

	if ("mediaSession" in navigator) {
		try {
			// Os handlers ficam com a rádio quando a prévia não está ativa:
			// só reagimos se há uma faixa de prévia carregada.
			navigator.mediaSession.setActionHandler("seekto", (d) => {
				if (currentId != null && Number.isFinite(d.seekTime)) audio.currentTime = d.seekTime;
			});
		} catch {}
	}

	// Qualquer outro <audio>/<video> que comece a tocar (a rádio, o
	// preview de vinhetas do admin...) pausa a prévia. "play" não borbulha,
	// por isso a captura.
	document.addEventListener(
		"play",
		(event) => {
			if (event.target === audio) return;
			// A rádio (ou outro áudio) voltou a tocar por outro caminho: não
			// há mais o que retomar quando a prévia terminar.
			resumeRadio = false;
			if (currentId != null && !audio.paused) audio.pause();
		},
		true,
	);

	document.addEventListener("click", (event) => {
		// "Ouvir tudo" da página do artista: começa pela primeira faixa da
		// lista (o "ended" segue para as próximas); se já há uma faixa da
		// lista tocando, funciona como play/pausa dela.
		const all = event.target.closest("[data-preview-playall]");
		if (all) {
			const list = document.querySelector("[data-preview-autonext]");
			const items = list ? [...list.querySelectorAll("[data-preview]")] : [];
			const current = items.find((el) => el.dataset.preview === String(currentId));
			if (current) {
				listMode = true;
				toggle(current);
			} else if (items.length) play(modes.shuffle ? pickRandom(items) : items[0], { list: true });
			return;
		}
		if (event.target.closest("[data-preview-shuffle]")) {
			modes.shuffle = !modes.shuffle;
			// Rodada nova a partir da faixa atual.
			played.clear();
			if (currentId != null) played.add(String(currentId));
			saveModes();
			paintModes();
			return;
		}
		const repeat = event.target.closest("[data-preview-repeat]");
		if (repeat) {
			if (repeat.dataset.previewRepeat === "one") modes.repeat = modes.repeat === "one" ? "off" : "one";
			else modes.repeat = { off: "all", all: "one", one: "off" }[modes.repeat];
			saveModes();
			paintModes();
			return;
		}
		const btn = event.target.closest("[data-preview-toggle]");
		if (!btn) return;
		const el = btn.closest("[data-preview]");
		if (!el) return;
		event.preventDefault();
		toggle(el);
	});

	// Volume: o slider da prévia grava no mesmo localStorage da rádio e avisa
	// o player (evento sdm:volume) na hora; o player faz o mesmo no sentido
	// contrário. Outras abas recebem a mudança pelo evento "storage".
	document.addEventListener("input", (event) => {
		const input = event.target.closest?.("[data-preview-volume]");
		if (!input) return;
		const v = Math.min(Math.max(Number(input.value), 0), 1);
		localStorage.setItem(volumeStorageKey, String(v));
		applyVolume(v, input);
		window.dispatchEvent(new CustomEvent("sdm:volume", { detail: { volume: v, source: "preview" } }));
	});
	window.addEventListener("sdm:volume", (event) => {
		if (event.detail?.source !== "preview") applyVolume();
	});
	window.addEventListener("storage", (event) => {
		if (event.key === volumeStorageKey) applyVolume();
		if (event.key === modesKey) {
			loadModes();
			paintModes();
		}
	});

	document.addEventListener("input", (event) => {
		const seek = event.target.closest?.("[data-preview-seek]");
		if (!seek) return;
		const el = seek.closest("[data-preview]");
		if (!el || el.dataset.preview !== String(currentId)) return;
		seeking = true;
		const ratio = Number(seek.value) / 1000;
		el.style.setProperty("--pv-progress", String(ratio));
		el.querySelectorAll("[data-preview-current]").forEach((t) => (t.textContent = formatTime(ratio * audio.duration)));
	});
	document.addEventListener("change", (event) => {
		const seek = event.target.closest?.("[data-preview-seek]");
		if (!seek) return;
		seeking = false;
		const el = seek.closest("[data-preview]");
		if (!el || el.dataset.preview !== String(currentId) || !Number.isFinite(audio.duration)) return;
		audio.currentTime = (Number(seek.value) / 1000) * audio.duration;
	});

	// Atalho de teclado na página da música: espaço toca/pausa a faixa
	// principal (fora de campos de texto e botões, que já tratam o espaço).
	document.addEventListener("keydown", (event) => {
		if (event.code !== "Space" || event.repeat) return;
		if (event.target.closest("input, textarea, select, button, a, [contenteditable]")) return;
		const main = document.querySelector("[data-preview-main]");
		if (!main) return;
		event.preventDefault();
		toggle(main);
	});

	// Compartilhar a página da música: share sheet nativo quando existe
	// (celular), senão copia o link.
	document.addEventListener("click", async (event) => {
		const btn = event.target.closest("[data-song-share]");
		if (!btn) return;
		const url = location.href.split("#")[0];
		const title = btn.dataset.songShare || document.title;
		if (navigator.share) {
			try {
				await navigator.share({ title, text: `${title} na Som do Mato`, url });
			} catch {}
			return;
		}
		const labelEl = btn.querySelector("[data-song-share-label]");
		try {
			await navigator.clipboard.writeText(url);
			if (labelEl) {
				const old = labelEl.textContent;
				labelEl.textContent = "Link copiado!";
				window.setTimeout(() => (labelEl.textContent = old), 2000);
			}
		} catch {
			window.prompt("Copie o link:", url);
		}
	});

	// Retorno do "Pedir" (lista .pv-feedback dentro da linha/hero): a música
	// nunca sai da tela — a mensagem aparece abaixo dela e some sozinha
	// (erros ficam mais tempo, para dar tempo de ler o motivo).
	const feedbackTimers = new WeakMap();
	const showFeedback = (list) => {
		window.clearTimeout(feedbackTimers.get(list));
		const item = list.firstElementChild;
		if (!item) return;
		const isError = item.classList.contains("text-red-400");
		feedbackTimers.set(
			list,
			window.setTimeout(() => {
				item.classList.add("pv-feedback-out");
				window.setTimeout(() => {
					if (item.parentNode === list) list.replaceChildren();
				}, 300);
			}, isError ? 7000 : 4000),
		);
	};
	const feedbackList = (event) => {
		const target = event.detail?.target;
		return target?.classList?.contains("pv-feedback") ? target : null;
	};
	document.addEventListener("htmx:afterSwap", (event) => {
		const list = feedbackList(event);
		if (list) showFeedback(list);
	});
	// Erros HTTP (limite de pedidos, token CSRF) e falhas de rede: o htmx não
	// troca o conteúdo nesses casos, então montamos a mensagem aqui — sem
	// isso o clique em "Pedir" ficava sem resposta nenhuma.
	const showError = (list, text) => {
		const li = document.createElement("li");
		li.className = "px-4 py-2 text-sm text-red-400";
		li.textContent = text;
		list.replaceChildren(li);
		showFeedback(list);
	};
	document.addEventListener("htmx:responseError", (event) => {
		const list = feedbackList(event);
		if (!list) return;
		const xhr = event.detail.xhr;
		const body = (xhr?.responseText || "").trim();
		const text =
			xhr?.status === 403
				? "Sessão expirada. Recarregue a página e tente de novo."
				: body && body.length < 200 && !body.startsWith("<")
					? body.charAt(0).toUpperCase() + body.slice(1)
					: "Não foi possível fazer o pedido agora.";
		showError(list, text);
	});
	document.addEventListener("htmx:sendError", (event) => {
		const list = feedbackList(event);
		if (list) showError(list, "Sem conexão. Tente de novo em instantes.");
	});

	// Navegação via hx-boost: se a faixa tocando não existe mais na página
	// nova, para (não deixamos áudio sem controle na tela); se existe (ex.:
	// do artista para a página da música), continua e só repinta.
	const afterNavigation = () => {
		if (currentId != null && containers(currentId).length === 0) stop();
		sync();
		paintReturnCard();
	};
	document.addEventListener("htmx:afterSettle", afterNavigation);
	document.addEventListener("htmx:historyRestore", afterNavigation);

	// A playlist (playlists.js) vai tocar: a prévia para e entrega a tarefa de
	// devolver a rádio no fim, se era dela.
	const handoff = () => {
		const had = resumeRadio;
		resumeRadio = false;
		if (currentId != null) {
			listMode = false;
			stop();
		}
		return had;
	};

	// Cartão "Rádio ao vivo" da página da música no celular (o player do
	// topo fica escondido ali): o botão age pelo botão do player e espelha o
	// estado dele (data-state do root, observado).
	let observedRadio = null;
	const radioObserver = new MutationObserver(() => paintRadioProxies());
	function paintRadioProxies() {
		const root = window.sdmPlayerRoot;
		const radioState = root?.isConnected ? root.dataset.state || "idle" : "idle";
		document.querySelectorAll("[data-radio-proxy]").forEach((btn) => {
			btn.dataset.radioState = radioState;
			btn.setAttribute("aria-label", radioState === "idle" ? "Ouvir a rádio ao vivo" : "Parar a rádio");
		});
		if (root && root !== observedRadio) {
			radioObserver.disconnect();
			radioObserver.observe(root, { attributes: true, attributeFilter: ["data-state"] });
			observedRadio = root;
		}
	}
	document.addEventListener("click", (event) => {
		const btn = event.target.closest("[data-radio-proxy]");
		if (!btn) return;
		const root = window.sdmPlayerRoot;
		if (root?.isConnected) root.querySelector("[data-player-toggle]")?.click();
	});
	document.addEventListener("htmx:afterSettle", paintRadioProxies);

	window.sdmPreview = { sync: () => (sync(), paintRadioProxies()), stop, handoff };
	paintRadioProxies();
	sync();
})();
