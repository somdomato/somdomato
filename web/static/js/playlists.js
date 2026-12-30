// Playlists do ouvinte: criadas e tocadas só no navegador, independentes da
// rádio e dos outros ouvintes. Tudo fica em localStorage:
//   sdm-playlists        { v: 1, lists: [{ id, name, created, updated, songs: [...] }] }
//   sdm-playlist-player  estado do mini player (playlist, fila, faixa, posição,
//                        aleatório e repetição) — sobrevive a recarregar a página
//
// Marcação fixa em components/playlist.templ (#pl-root, com hx-preserve: o
// mesmo nó e este áudio continuam vivos entre as navegações via hx-boost).
// Botões espalhados pelas páginas:
//   [data-pl-add="<id>"] + data-pl-song-title/-artist/-cover/-path/-artist-path
//                         abre o seletor "salvar em playlist" para a faixa
//   [data-pl-add-all]     salva todas as faixas com [data-pl-add] dentro de
//                         [data-pl-collect] (data-pl-name sugere o nome)
//   [data-pl-open-library="lists|now"]  abre a biblioteca
//   [data-pl-shelf]       prateleira "Suas playlists" (montada aqui)
//
// Convivência com a rádio e com a prévia (song-preview.js): só um áudio toca
// por vez. Tocar a playlist pausa a rádio e a prévia; a rádio (ou a prévia)
// começar pausa a playlist. Se foi a playlist que pausou a rádio, a rádio volta
// sozinha quando a playlist termina — a mesma regra da prévia.
//
// O htmx reexecuta este <script> a cada navegação (hx-preserve com
// moveBefore): a guarda abaixo evita instalar tudo de novo; o repintar da
// página nova fica no listener de htmx:afterSettle.
(() => {
	if (window.sdmPlaylists) return;

	const LISTS_KEY = "sdm-playlists";
	const PLAYER_KEY = "sdm-playlist-player";
	const VOLUME_KEY = "sdm-volume";
	const DEFAULT_COVER = "/static/images/logotipo.svg";
	const MAX_NAME = 60;

	const $ = (id) => document.getElementById(id);
	const escapeHTML = (text) =>
		String(text ?? "").replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" })[c]);
	const internal = (url) => (typeof url === "string" && url.startsWith("/") && !url.startsWith("//") ? url : "");
	const imageURL = (url) => internal(url) || (typeof url === "string" && /^https:\/\//.test(url) ? url : "");
	const countLabel = (n) => `${n} música${n === 1 ? "" : "s"}`;
	const uid = () => Date.now().toString(36) + Math.random().toString(36).slice(2, 8);
	const cleanName = (name) => String(name ?? "").replace(/\s+/g, " ").trim().slice(0, MAX_NAME);
	const shuffled = (arr) => {
		const a = arr.slice();
		for (let i = a.length - 1; i > 0; i--) {
			const j = Math.floor(Math.random() * (i + 1));
			[a[i], a[j]] = [a[j], a[i]];
		}
		return a;
	};
	// Cor própria de cada playlist (capa sem músicas, detalhes do card).
	const hueOf = (id) => {
		let h = 0;
		for (const c of String(id)) h = (h * 31 + c.charCodeAt(0)) % 360;
		return h;
	};

	// ── Armazenamento ────────────────────────────────────────────────────
	const readJSON = (key) => {
		try {
			return JSON.parse(localStorage.getItem(key) || "null");
		} catch {
			return null;
		}
	};
	const writeJSON = (key, value, { quiet = false } = {}) => {
		try {
			localStorage.setItem(key, JSON.stringify(value));
			return true;
		} catch {
			if (!quiet) toast("Não deu para salvar: o armazenamento do navegador está cheio ou bloqueado.");
			return false;
		}
	};

	const cleanSong = (s) => {
		const id = String(s?.id ?? "").trim();
		if (!/^\d+$/.test(id)) return null;
		return {
			id,
			title: String(s.title || "Sem título").slice(0, 200),
			artist: String(s.artist || "").slice(0, 200),
			cover: imageURL(s.cover) || DEFAULT_COVER,
			path: internal(s.path),
			artistPath: internal(s.artistPath),
		};
	};
	const uniqueSongs = (songs) => {
		const seen = new Set();
		return songs.filter((s) => s && !seen.has(s.id) && seen.add(s.id));
	};

	const loadLists = () => {
		const raw = readJSON(LISTS_KEY);
		const arr = Array.isArray(raw?.lists) ? raw.lists : [];
		const ids = new Set();
		return arr
			.filter((l) => l && typeof l === "object")
			.map((l) => {
				let id = String(l.id || "");
				if (!id || ids.has(id)) id = uid();
				ids.add(id);
				return {
					id,
					name: cleanName(l.name) || "Playlist",
					created: Number(l.created) || Date.now(),
					updated: Number(l.updated) || Date.now(),
					songs: uniqueSongs((Array.isArray(l.songs) ? l.songs : []).map(cleanSong)),
				};
			});
	};

	let lists = loadLists();
	const saveLists = () => writeJSON(LISTS_KEY, { v: 1, lists });
	const findList = (id) => lists.find((l) => l.id === id) || null;
	const songIn = (list, id) => list?.songs.find((s) => s.id === id) || null;

	const defaultName = () => {
		let i = lists.length + 1;
		while (lists.some((l) => l.name === `Minha playlist ${i}`)) i++;
		return `Minha playlist ${i}`;
	};

	const createList = (name, songs = []) => {
		const now = Date.now();
		const list = { id: uid(), name: cleanName(name) || defaultName(), created: now, updated: now, songs: uniqueSongs(songs) };
		lists.unshift(list);
		saveLists();
		changed();
		return list;
	};

	const addSongs = (list, songs) => {
		const have = new Set(list.songs.map((s) => s.id));
		const fresh = uniqueSongs(songs).filter((s) => !have.has(s.id));
		if (!fresh.length) return 0;
		list.songs.push(...fresh);
		list.updated = Date.now();
		saveLists();
		changed();
		return fresh.length;
	};

	const removeSong = (list, id) => {
		const i = list.songs.findIndex((s) => s.id === id);
		if (i < 0) return null;
		const [song] = list.songs.splice(i, 1);
		list.updated = Date.now();
		saveLists();
		changed();
		return { song, index: i };
	};

	const moveSong = (list, from, to) => {
		if (from === to || from < 0 || to < 0 || from >= list.songs.length || to >= list.songs.length) return;
		const [song] = list.songs.splice(from, 1);
		list.songs.splice(to, 0, song);
		list.updated = Date.now();
		saveLists();
		changed();
	};

	const renameList = (list, name) => {
		const clean = cleanName(name);
		if (!clean || clean === list.name) return false;
		list.name = clean;
		list.updated = Date.now();
		saveLists();
		changed();
		return true;
	};

	const deleteList = (id) => {
		const i = lists.findIndex((l) => l.id === id);
		if (i < 0) return null;
		const [list] = lists.splice(i, 1);
		if (P.listId === id) closePlayer();
		saveLists();
		changed();
		return { list, index: i };
	};

	// ── Player ───────────────────────────────────────────────────────────
	// P.order é a fila (ids na ordem de execução: a da playlist, ou embaralhada
	// no modo aleatório) e P.pos o índice da faixa atual nela. Se a faixa atual
	// sai da playlist enquanto toca, ela segue até o fim e P.pos passa a
	// apontar para logo antes da próxima — "próxima" é sempre P.pos + 1.
	const audio = new Audio();
	audio.preload = "auto";
	const P = { listId: null, order: [], pos: -1, cur: null, shuffle: false, repeat: "off" };
	let state = "idle"; // idle (nada carregado) | paused | loading | playing
	let loadedId = null; // faixa cuja fonte está no <audio>
	let pendingSeek = 0; // posição a restaurar quando os metadados chegarem
	let resumeRadio = false;
	let errorStreak = 0;
	let lastSave = 0;

	const currentList = () => findList(P.listId);
	const srcFor = (song) => `/music/file/${encodeURIComponent(song.id)}`;
	const isActive = () => state === "playing" || state === "loading";

	const savePlayer = () => {
		lastSave = Date.now();
		writeJSON(
			PLAYER_KEY,
			{
				listId: P.cur ? P.listId : null,
				order: P.cur ? P.order : [],
				curId: P.cur?.id ?? null,
				t: P.cur ? Math.floor((loadedId === P.cur.id ? audio.currentTime : pendingSeek) || 0) : 0,
				shuffle: P.shuffle,
				repeat: P.repeat,
			},
			{ quiet: true },
		);
	};

	// Reaproveita a fila atual depois de mudanças na playlist (faixas novas,
	// removidas ou reordenadas) sem interromper a faixa tocando.
	const reconcileOrder = (list) => {
		const ids = list.songs.map((s) => s.id);
		const idSet = new Set(ids);
		const curId = P.cur?.id;
		const nextSurvivor = () => P.order.slice(P.pos + 1).find((id) => idSet.has(id));
		if (!P.shuffle) {
			const at = curId ? ids.indexOf(curId) : -1;
			if (at >= 0) {
				P.order = ids;
				P.pos = at;
				return;
			}
			const nextId = nextSurvivor();
			P.order = ids;
			P.pos = nextId ? ids.indexOf(nextId) - 1 : ids.length - 1;
			return;
		}
		const kept = P.order.filter((id) => idSet.has(id));
		let pos;
		if (curId && idSet.has(curId)) pos = kept.indexOf(curId);
		else {
			const nextId = nextSurvivor();
			pos = nextId ? kept.indexOf(nextId) - 1 : kept.length - 1;
		}
		const keptSet = new Set(kept);
		// Faixas novas entram em posições aleatórias entre as que ainda vão tocar.
		for (const id of ids) {
			if (keptSet.has(id)) continue;
			const at = pos + 1 + Math.floor(Math.random() * (kept.length - pos));
			kept.splice(at, 0, id);
		}
		P.order = kept;
		P.pos = pos;
	};

	const restorePlayer = () => {
		const raw = readJSON(PLAYER_KEY);
		if (!raw) return;
		P.shuffle = raw.shuffle === true;
		P.repeat = ["off", "all", "one"].includes(raw.repeat) ? raw.repeat : "off";
		const list = findList(String(raw.listId ?? ""));
		if (!list || !list.songs.length) return;
		const cur = songIn(list, String(raw.curId ?? "")) || list.songs[0];
		P.listId = list.id;
		P.cur = cur;
		P.order = Array.isArray(raw.order) ? raw.order.map(String) : [];
		P.pos = P.order.indexOf(cur.id);
		reconcileOrder(list);
		pendingSeek = Math.max(Number(raw.t) || 0, 0);
		state = "paused";
	};

	// ── Rádio, prévia e controles do sistema ────────────────────────────
	const radioRoot = () => (window.sdmPlayerRoot?.isConnected ? window.sdmPlayerRoot : null);

	// Assume o som: pausa a rádio (pelo botão do player, para o player.js
	// manter estado e ícones coerentes) e a prévia, lembrando se a rádio deve
	// voltar quando a playlist acabar.
	const takeOver = () => {
		if (window.sdmPreview?.handoff?.()) resumeRadio = true;
		const root = radioRoot();
		if (root && root.dataset.state && root.dataset.state !== "idle") {
			resumeRadio = true;
			root.querySelector("[data-player-toggle]")?.click();
		}
	};

	const restoreRadio = () => {
		if (!resumeRadio) return;
		resumeRadio = false;
		const root = radioRoot();
		if (root && (root.dataset.state || "idle") === "idle") root.dispatchEvent(new CustomEvent("sdm:radio-play"));
	};

	const media = "mediaSession" in navigator ? navigator.mediaSession : null;
	let savedMetadata = null;
	let ownsSession = false;
	const setHandler = (action, handler) => {
		try {
			media.setActionHandler(action, handler);
		} catch {}
	};
	const claimSession = () => {
		if (!media) return;
		if (!ownsSession) {
			savedMetadata = media.metadata || null;
			ownsSession = true;
		}
		if (P.cur && window.MediaMetadata) {
			media.metadata = new MediaMetadata({
				title: P.cur.title,
				artist: P.cur.artist,
				album: currentList()?.name || "Som do Mato",
				artwork: [{ src: new URL(P.cur.cover, location.href).href }],
			});
		}
		setHandler("play", () => play());
		setHandler("pause", () => audio.pause());
		setHandler("nexttrack", () => next());
		setHandler("previoustrack", () => prev());
	};
	// Devolve os controles do sistema à rádio (o player.js registra os dele
	// uma única vez; estes fazem o mesmo, pelo botão do player).
	const releaseSession = () => {
		if (!media || !ownsSession) return;
		ownsSession = false;
		media.metadata = savedMetadata;
		savedMetadata = null;
		setHandler("play", () => {
			const root = radioRoot();
			if (root && (root.dataset.state || "idle") === "idle") root.querySelector("[data-player-toggle]")?.click();
		});
		setHandler("pause", () => {
			const root = radioRoot();
			if (root && root.dataset.state !== "idle") root.querySelector("[data-player-toggle]")?.click();
		});
		setHandler("nexttrack", null);
		setHandler("previoustrack", null);
	};

	const storedVolume = () => {
		const raw = localStorage.getItem(VOLUME_KEY);
		const v = Number(raw);
		return raw !== null && Number.isFinite(v) ? Math.min(Math.max(v, 0), 1) : 0.8;
	};
	const applyVolume = (v = storedVolume(), skip = null) => {
		audio.volume = v;
		document.querySelectorAll("[data-pl-volume]").forEach((input) => {
			if (input !== skip) input.value = String(v);
			input.style.setProperty("--vol", `${v * 100}%`);
		});
	};

	// ── Controle de reprodução ───────────────────────────────────────────
	const setState = (next) => {
		const wasActive = isActive();
		state = next;
		// Tocar ↔ pausar muda textos e destaques da biblioteca e da prateleira.
		if (wasActive !== isActive()) {
			renderShelves();
			renderLibrary();
		}
		paintControls();
		if (media && ownsSession) media.playbackState = next === "playing" ? "playing" : "paused";
	};

	const play = () => {
		if (!P.cur) return;
		if (loadedId !== P.cur.id) {
			audio.src = srcFor(P.cur);
			loadedId = P.cur.id;
		}
		takeOver();
		applyVolume();
		claimSession();
		setState("loading");
		audio.play().catch((err) => {
			if (err.name === "AbortError") return; // trocou de faixa no meio
			setState("paused");
		});
	};

	const pause = () => audio.pause();
	const toggle = () => (isActive() ? pause() : play());

	const loadTrack = (song, { autoplay = true } = {}) => {
		if (!song) return;
		P.cur = song;
		P.pos = P.order.indexOf(song.id);
		pendingSeek = 0;
		if (autoplay) play();
		else {
			if (loadedId !== song.id) {
				audio.pause();
				audio.removeAttribute("src");
				audio.load();
				loadedId = null;
			}
			setState("paused");
		}
		savePlayer();
		render();
	};

	const songAt = (i) => songIn(currentList(), P.order[i]);

	const playList = (id, { startId = null, shuffle } = {}) => {
		const list = findList(id);
		if (!list) return;
		if (!list.songs.length) {
			toast(`“${list.name}” ainda não tem músicas.`);
			return;
		}
		if (typeof shuffle === "boolean") P.shuffle = shuffle;
		const ids = list.songs.map((s) => s.id);
		const first = startId && ids.includes(startId) ? startId : null;
		if (P.shuffle) {
			const rest = shuffled(ids.filter((x) => x !== first));
			P.order = first ? [first, ...rest] : rest;
		} else P.order = ids;
		P.listId = list.id;
		errorStreak = 0;
		loadTrack(songIn(list, first || P.order[0]));
	};

	// Recomeça a fila no modo aleatório sem repetir de cara a última faixa.
	const reshuffle = () => {
		const last = P.cur?.id;
		let order = shuffled(P.order);
		if (order.length > 1 && order[0] === last) order.push(order.shift());
		P.order = order;
	};

	const next = ({ auto = false } = {}) => {
		if (!P.cur || !P.order.length) return;
		const i = P.pos + 1;
		if (i < P.order.length) return loadTrack(songAt(i));
		if (P.repeat !== "off") {
			if (P.shuffle) reshuffle();
			return loadTrack(songAt(0));
		}
		// Fim da playlist: volta para o começo, parada, e devolve o som à rádio.
		loadTrack(songAt(0), { autoplay: false });
		if (auto) {
			toast("Fim da playlist.");
			restoreRadio();
		}
	};

	const prev = () => {
		if (!P.cur) return;
		if (loadedId === P.cur.id && audio.currentTime > 3) {
			audio.currentTime = 0;
			if (!isActive()) play();
			return;
		}
		const inQueue = P.order[P.pos] === P.cur.id;
		const i = inQueue ? P.pos - 1 : P.pos;
		if (i >= 0) return loadTrack(songAt(i));
		if (P.repeat !== "off" && P.order.length) return loadTrack(songAt(P.order.length - 1));
		if (loadedId === P.cur.id) audio.currentTime = 0;
		play();
	};

	const toggleShuffle = () => {
		P.shuffle = !P.shuffle;
		const list = currentList();
		if (list && P.cur) {
			const ids = list.songs.map((s) => s.id);
			if (P.shuffle) {
				P.order = [P.cur.id, ...shuffled(ids.filter((x) => x !== P.cur.id))];
				P.pos = 0;
			} else {
				P.order = ids;
				P.pos = ids.indexOf(P.cur.id);
			}
		}
		toast(P.shuffle ? "Aleatório ligado" : "Aleatório desligado");
		savePlayer();
		render();
	};

	const cycleRepeat = () => {
		P.repeat = { off: "all", all: "one", one: "off" }[P.repeat];
		toast({ all: "Repetindo a playlist", one: "Repetindo esta música", off: "Repetição desligada" }[P.repeat]);
		savePlayer();
		paintControls();
	};

	const closePlayer = () => {
		const wasActive = isActive();
		audio.pause();
		audio.removeAttribute("src");
		audio.load();
		loadedId = null;
		P.listId = null;
		P.cur = null;
		P.order = [];
		P.pos = -1;
		pendingSeek = 0;
		state = "idle";
		releaseSession();
		savePlayer();
		render();
		if (wasActive) restoreRadio();
		else resumeRadio = false;
	};

	audio.addEventListener("waiting", () => setState("loading"));
	audio.addEventListener("playing", () => {
		errorStreak = 0;
		setState("playing");
	});
	audio.addEventListener("pause", () => {
		if (P.cur && state !== "idle" && !audio.ended) setState("paused");
		savePlayer();
	});
	audio.addEventListener("loadedmetadata", () => {
		if (pendingSeek > 0 && pendingSeek < audio.duration - 2) audio.currentTime = pendingSeek;
		pendingSeek = 0;
		paintProgress();
	});
	audio.addEventListener("durationchange", paintProgress);
	audio.addEventListener("timeupdate", () => {
		paintProgress();
		if (Date.now() - lastSave > 5000) savePlayer();
	});
	audio.addEventListener("ended", () => {
		if (P.repeat === "one") {
			audio.currentTime = 0;
			play();
			return;
		}
		next({ auto: true });
	});
	audio.addEventListener("error", () => {
		if (!audio.getAttribute("src") || !P.cur) return;
		const failed = P.cur;
		loadedId = null;
		errorStreak += 1;
		// Faixa removida do acervo (ou falha de rede): pula para a próxima,
		// sem entrar em loop se nenhuma da fila tocar.
		if (errorStreak >= Math.max(P.order.length, 1)) {
			errorStreak = 0;
			setState("paused");
			toast("Não foi possível tocar esta playlist agora.");
			restoreRadio();
			return;
		}
		toast(`Não deu para tocar “${failed.title}”. Pulando…`);
		const i = P.pos + 1;
		if (i < P.order.length) loadTrack(songAt(i));
		else if (P.order.length) loadTrack(songAt(0));
	});

	// A rádio (ou qualquer outro <audio> da página) começou a tocar: a
	// playlist pausa e não há mais rádio para retomar. "play" não borbulha.
	document.addEventListener(
		"play",
		(event) => {
			if (event.target === audio) return;
			resumeRadio = false;
			if (!audio.paused) audio.pause();
			releaseSession();
		},
		true,
	);
	// A prévia (song-preview.js) começou: pausa a playlist e passa adiante a
	// responsabilidade de devolver a rádio, se era nossa.
	window.addEventListener("sdm:preview-play", (event) => {
		if (!audio.paused) audio.pause();
		releaseSession();
		if (resumeRadio && event.detail) {
			event.detail.resumeRadio = true;
			resumeRadio = false;
		}
	});

	window.addEventListener("sdm:volume", (event) => {
		if (event.detail?.source !== "playlist") applyVolume();
	});
	window.addEventListener("storage", (event) => {
		if (event.key === VOLUME_KEY) applyVolume();
		if (event.key === LISTS_KEY) {
			lists = loadLists();
			if (P.listId && !currentList()) closePlayer();
			changed();
		}
	});
	window.addEventListener("pagehide", savePlayer);

	// ── Toast ────────────────────────────────────────────────────────────
	let toastTimer;
	function toast(text, action) {
		const el = $("pl-toast");
		if (!el) return;
		el.replaceChildren();
		const span = document.createElement("span");
		span.textContent = text;
		el.append(span);
		if (action) {
			const btn = document.createElement("button");
			btn.type = "button";
			btn.className = "pl-toast-action";
			btn.textContent = action.label;
			btn.addEventListener("click", () => {
				el.classList.remove("is-shown");
				action.run();
			});
			el.append(btn);
		}
		// popover="manual": entra na camada de topo, acima de um <dialog>
		// aberto (re-exibir o coloca por cima do último aberto).
		if (el.showPopover) {
			try {
				if (el.matches(":popover-open")) el.hidePopover();
				el.showPopover();
			} catch {}
		}
		el.classList.remove("is-shown");
		void el.offsetWidth;
		el.classList.add("is-shown");
		window.clearTimeout(toastTimer);
		toastTimer = window.setTimeout(() => {
			el.classList.remove("is-shown");
			toastTimer = window.setTimeout(() => {
				try {
					el.hidePopover?.();
				} catch {}
			}, 300);
		}, action ? 5000 : 2600);
	}

	// ── Ícones (reaproveitados da marcação do mini player) ──────────────
	const icon = (action) => $("pl-dock")?.querySelector(`[data-pl-action="${action}"]`)?.innerHTML || "";
	const svg = {
		plus: '<svg class="h-5 w-5" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" aria-hidden="true"><path d="M12 5v14M5 12h14"/></svg>',
		check: '<svg class="h-4 w-4" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="3" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M20 6 9 17l-5-5"/></svg>',
		back: '<svg class="h-4 w-4" viewBox="0 0 20 20" fill="currentColor" aria-hidden="true"><path fill-rule="evenodd" d="M17 10a.75.75 0 0 1-.75.75H5.61l4.16 3.96a.75.75 0 1 1-1.04 1.08l-5.5-5.25a.75.75 0 0 1 0-1.08l5.5-5.25a.75.75 0 1 1 1.04 1.08L5.61 9.25h10.64A.75.75 0 0 1 17 10Z" clip-rule="evenodd"/></svg>',
		trash: '<svg class="h-4 w-4" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M3 6h18M8 6V4h8v2M19 6l-1 14H6L5 6"/></svg>',
		x: '<svg class="h-4 w-4" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" aria-hidden="true"><path d="M6 6l12 12M18 6L6 18"/></svg>',
		grip: '<svg class="h-4 w-4" viewBox="0 0 24 24" fill="currentColor" aria-hidden="true"><circle cx="9" cy="6" r="1.6"/><circle cx="15" cy="6" r="1.6"/><circle cx="9" cy="12" r="1.6"/><circle cx="15" cy="12" r="1.6"/><circle cx="9" cy="18" r="1.6"/><circle cx="15" cy="18" r="1.6"/></svg>',
		pencil: '<svg class="h-4 w-4" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M12 20h9"/><path d="M16.5 3.5a2.12 2.12 0 0 1 3 3L7 19l-4 1 1-4Z"/></svg>',
		note: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M9 18V5l12-2v13"/><circle cx="6" cy="18" r="3"/><circle cx="18" cy="16" r="3"/></svg>',
		eq: '<span class="pv-eq" aria-hidden="true"><span></span><span></span><span></span><span></span></span>',
	};

	// Capa da playlist: mosaico com até 4 capas diferentes (1 capa ocupa
	// tudo); sem músicas, um degradê na cor da playlist.
	const mosaic = (list, cls = "") => {
		const covers = [...new Set(list.songs.map((s) => s.cover).filter((c) => c && c !== DEFAULT_COVER))];
		if (!covers.length && list.songs.length) covers.push(DEFAULT_COVER);
		const style = `style="--pl-hue:${hueOf(list.id)}"`;
		if (!covers.length) return `<span class="pl-mosaic pl-mosaic-empty ${cls}" ${style}>${svg.note}</span>`;
		const tiles = covers.length >= 4 ? covers.slice(0, 4) : covers.slice(0, 1);
		return `<span class="pl-mosaic ${tiles.length === 4 ? "is-grid" : ""} ${cls}" ${style}>${tiles
			.map((c) => `<span class="cover"><img src="${escapeHTML(c)}" alt="" loading="lazy" decoding="async"></span>`)
			.join("")}</span>`;
	};

	const playingListId = () => (P.cur && isActive() ? P.listId : null);

	// Arte da seção, renderizada pelo servidor (PlaylistDock em playlist.templ).
	const artHTML = () => $("pl-art")?.innerHTML.trim() || "";

	// ── Prateleira "Suas playlists" ──────────────────────────────────────
	const shelfHTML = () => {
		if (!lists.length) {
			return `<div class="pl-shelf-empty">
				<div class="pl-shelf-empty-art">${artHTML()}</div>
				<div class="min-w-0 flex-1">
					<p class="pl-shelf-empty-title">Monte a trilha sonora do seu jeito</p>
					<p class="pl-shelf-empty-text">Junte as músicas que você curte e ouça quando quiser, com aleatório e repetição — sem depender da programação da rádio.</p>
				</div>
				<button type="button" data-pl-new class="pl-shelf-empty-btn">${svg.plus}<span>Criar playlist</span></button>
			</div>`;
		}
		const playing = playingListId();
		return (
			`<button type="button" data-pl-new class="pl-card pl-card-new"><span class="pl-mosaic pl-mosaic-new">${svg.plus}</span><span class="pl-card-name">Nova playlist</span><span class="pl-card-count">Criar</span></button>` +
			lists
				.map((l) => {
					const isPlaying = playing === l.id;
					return `<div class="pl-card${isPlaying ? " is-playing" : ""}${P.listId === l.id && P.cur ? " is-loaded" : ""}">
						<button type="button" data-pl-open-list="${escapeHTML(l.id)}" class="pl-card-main" aria-label="Abrir ${escapeHTML(l.name)}">
							${mosaic(l)}
							<span class="pl-card-name">${escapeHTML(l.name)}</span>
							<span class="pl-card-count">${isPlaying ? `${svg.eq} Tocando` : countLabel(l.songs.length)}</span>
						</button>
						${
							l.songs.length
								? `<button type="button" data-pl-play-list="${escapeHTML(l.id)}" class="pl-card-play" aria-label="${isPlaying ? "Pausar" : "Tocar"} ${escapeHTML(l.name)}">${icon("toggle")}</button>`
								: ""
						}
					</div>`;
				})
				.join("")
		);
	};

	const renderShelves = () => {
		document.querySelectorAll("[data-pl-shelf]").forEach((section) => {
			section.hidden = false;
			const box = section.querySelector("[data-pl-shelf-items]");
			if (!box) return;
			const html = shelfHTML();
			// Só troca o conteúdo se mudou: preserva a rolagem horizontal.
			if (box.dataset.plSig === html) return paintShelfState(box);
			box.dataset.plSig = html;
			box.innerHTML = html;
			paintShelfState(box);
		});
	};
	// O botão de play dos cards usa os ícones do mini player (play / pausa /
	// carregando conforme data-state).
	const paintShelfState = (box) => {
		box.querySelectorAll(".pl-card").forEach((card) => {
			const id = card.querySelector("[data-pl-play-list]")?.dataset.plPlayList;
			card.dataset.state = id && id === P.listId && P.cur ? state : "idle";
		});
	};

	// ── Biblioteca (Tocando / Minhas playlists / uma playlist) ──────────
	let view = { tab: "lists", listId: null };
	let confirmDelete = null;

	const queueRow = (song, i, isCurrent) => `
		<li class="pl-row${isCurrent ? " is-current" : ""}" ${isCurrent ? 'aria-current="true"' : ""}>
			<button type="button" class="pl-row-main" data-pl-play-at="${escapeHTML(song.id)}" aria-label="Tocar ${escapeHTML(song.title)}">
				<span class="pl-row-idx"><span class="pl-row-num">${i + 1}</span>${svg.eq}</span>
				<span class="pl-row-cover cover"><img src="${escapeHTML(song.cover)}" alt="" loading="lazy" decoding="async"></span>
				<span class="pl-row-text"><span class="pl-row-title">${escapeHTML(song.title)}</span><span class="pl-row-artist">${escapeHTML(song.artist)}</span></span>
			</button>
		</li>`;

	const nowHTML = () => {
		const list = currentList();
		if (!P.cur || !list) {
			return `<div class="pl-empty">
				<span class="pl-empty-art" aria-hidden="true">${svg.note}</span>
				<p class="pl-empty-title">Nada tocando por aqui</p>
				<p class="pl-empty-text">Escolha uma das suas playlists para ouvir no seu ritmo, independente da rádio.</p>
				<button type="button" data-pl-tab="lists" class="pl-btn pl-btn-primary">Ver minhas playlists</button>
			</div>`;
		}
		const song = P.cur;
		const titleTag = song.path
			? `<a href="${escapeHTML(song.path)}" class="pl-now-title">${escapeHTML(song.title)}</a>`
			: `<p class="pl-now-title">${escapeHTML(song.title)}</p>`;
		const artistTag = song.artistPath
			? `<a href="${escapeHTML(song.artistPath)}" class="pl-now-artist">${escapeHTML(song.artist)}</a>`
			: `<p class="pl-now-artist">${escapeHTML(song.artist)}</p>`;
		const upcoming = P.order.map((id) => songIn(list, id)).filter(Boolean);
		return `<div class="pl-now" data-pl-player>
			<div class="pl-now-hero">
				<img src="${escapeHTML(song.cover)}" alt="" aria-hidden="true" class="pl-now-backdrop">
				<span class="pl-now-art cover"><img src="${escapeHTML(song.cover)}" alt="${escapeHTML(song.title)}" decoding="async"></span>
				<div class="pl-now-meta">
					<button type="button" data-pl-open-list="${escapeHTML(list.id)}" class="pl-now-list">${svg.eq}<span>${escapeHTML(list.name)}</span></button>
					${titleTag}
					${artistTag}
				</div>
			</div>
			<div class="pl-now-seek">
				<input type="range" min="0" max="1000" step="1" value="0" disabled data-pl-seek aria-label="Posição da música" class="pv-seek w-full">
				<div class="pl-now-times"><span data-pl-time-cur>0:00</span><span data-pl-time-dur>--:--</span></div>
			</div>
			<div class="pl-now-controls">
				<button type="button" data-pl-action="shuffle" aria-pressed="false" aria-label="Modo aleatório" class="pl-ctl pl-ctl-mode pl-ctl-lg">${icon("shuffle")}</button>
				<button type="button" data-pl-action="prev" aria-label="Anterior" class="pl-ctl pl-ctl-lg">${icon("prev")}</button>
				<button type="button" data-pl-action="toggle" aria-label="Tocar" class="pl-play pl-play-lg">${icon("toggle")}</button>
				<button type="button" data-pl-action="next" aria-label="Próxima" class="pl-ctl pl-ctl-lg">${icon("next")}</button>
				<button type="button" data-pl-action="repeat" aria-label="Repetir" class="pl-ctl pl-ctl-mode pl-ctl-lg">${icon("repeat")}</button>
			</div>
			<p class="pl-now-mode" data-pl-mode-text></p>
			<label class="pl-now-volume" title="Volume">
				<svg class="h-4 w-4 shrink-0" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><polygon points="11 5 6 9 2 9 2 15 6 15 11 19 11 5"/><path d="M15.54 8.46a5 5 0 0 1 0 7.07"/></svg>
				<input type="range" min="0" max="1" step="0.01" value="0.8" data-pl-volume aria-label="Volume" class="volume-range w-full cursor-pointer">
			</label>
			<div class="pl-section-head"><h3>Fila${P.shuffle ? " · aleatória" : ""}</h3><span>${countLabel(upcoming.length)}</span></div>
			<ol class="pl-rows" data-pl-queue>${upcoming.map((s, i) => queueRow(s, i, s.id === song.id)).join("")}</ol>
			<div class="pl-now-foot">
				<button type="button" data-pl-action="close" class="pl-btn pl-btn-ghost">${svg.x}<span>Fechar player</span></button>
			</div>
		</div>`;
	};

	const listsHTML = () => {
		const playing = playingListId();
		const rows = lists
			.map(
				(l) => `<li class="pl-list-row${playing === l.id ? " is-playing" : ""}">
					<button type="button" data-pl-open-list="${escapeHTML(l.id)}" class="pl-list-main">
						${mosaic(l, "pl-mosaic-sm")}
						<span class="min-w-0 flex-1">
							<span class="pl-list-name">${escapeHTML(l.name)}</span>
							<span class="pl-list-count">${playing === l.id ? `${svg.eq} Tocando agora · ` : ""}${countLabel(l.songs.length)}</span>
						</span>
					</button>
					${
						l.songs.length
							? `<button type="button" data-pl-play-list="${escapeHTML(l.id)}" class="pl-round-play" data-state="${P.listId === l.id && P.cur ? state : "idle"}" aria-label="Tocar ${escapeHTML(l.name)}">${icon("toggle")}</button>`
							: ""
					}
				</li>`,
			)
			.join("");
		return `<div class="pl-lists">
			${artHTML()}
			<button type="button" data-pl-new class="pl-new-row"><span class="pl-mosaic pl-mosaic-sm pl-mosaic-new">${svg.plus}</span><span class="pl-list-name">Nova playlist</span></button>
			${
				lists.length
					? `<ul class="pl-list-rows">${rows}</ul>`
					: `<div class="pl-empty pl-empty-sm">
						<p class="pl-empty-title">Você ainda não tem playlists</p>
						<p class="pl-empty-text">Toque em <span class="pl-inline-ico">${svg.plus}</span> ao lado de qualquer música para salvá-la numa playlist.</p>
						<a href="/artistas" class="pl-btn pl-btn-ghost">Explorar artistas</a>
					</div>`
			}
		</div>`;
	};

	const detailHTML = (list) => {
		const isLoaded = P.listId === list.id && P.cur;
		const playing = playingListId() === list.id;
		const rows = list.songs
			.map(
				(s, i) => `<li class="pl-row pl-row-edit${isLoaded && P.cur.id === s.id ? " is-current" : ""}" data-pl-row="${i}">
					<button type="button" class="pl-drag" data-pl-drag aria-label="Mover ${escapeHTML(s.title)} (use as setas)" title="Arraste para reordenar">${svg.grip}</button>
					<button type="button" class="pl-row-main" data-pl-play-at="${escapeHTML(s.id)}" data-pl-in="${escapeHTML(list.id)}" aria-label="Tocar ${escapeHTML(s.title)}">
						<span class="pl-row-cover cover"><img src="${escapeHTML(s.cover)}" alt="" loading="lazy" decoding="async"></span>
						<span class="pl-row-text"><span class="pl-row-title">${escapeHTML(s.title)}</span><span class="pl-row-artist">${escapeHTML(s.artist)}</span></span>
						${svg.eq}
					</button>
					<button type="button" class="pl-row-remove" data-pl-remove="${escapeHTML(s.id)}" data-pl-in="${escapeHTML(list.id)}" aria-label="Tirar ${escapeHTML(s.title)} da playlist" title="Tirar da playlist">${svg.x}</button>
				</li>`,
			)
			.join("");
		const confirming = confirmDelete === list.id;
		return `<div class="pl-detail" style="--pl-hue:${hueOf(list.id)}">
			<button type="button" data-pl-tab="lists" class="pl-back">${svg.back}<span>Minhas playlists</span></button>
			<div class="pl-detail-hero">
				${mosaic(list, "pl-mosaic-lg")}
				<div class="min-w-0 flex-1">
					<p class="pl-eyebrow">Playlist</p>
					<label class="pl-name-wrap">
						<input type="text" value="${escapeHTML(list.name)}" maxlength="${MAX_NAME}" data-pl-rename="${escapeHTML(list.id)}" enterkeyhint="done" aria-label="Nome da playlist" class="pl-name-input">
						<span class="pl-name-pencil">${svg.pencil}</span>
					</label>
					<p class="pl-detail-count">${countLabel(list.songs.length)}</p>
				</div>
			</div>
			<div class="pl-detail-actions">
				${
					list.songs.length
						? `<button type="button" data-pl-play-list="${escapeHTML(list.id)}" class="pl-btn pl-btn-primary" data-state="${isLoaded ? state : "idle"}">${icon("toggle")}<span>${playing ? "Pausar" : "Tocar"}</span></button>
							<button type="button" data-pl-shuffle-list="${escapeHTML(list.id)}" class="pl-btn pl-btn-ghost">${icon("shuffle")}<span>Aleatório</span></button>`
						: ""
				}
				<button type="button" data-pl-delete="${escapeHTML(list.id)}" class="pl-btn pl-btn-danger${confirming ? " is-confirming" : ""}" aria-label="${confirming ? "Confirmar: apagar playlist" : "Apagar playlist"}">${svg.trash}<span>${confirming ? "Apagar mesmo?" : ""}</span></button>
			</div>
			${
				list.songs.length
					? `<ol class="pl-rows" data-pl-sortable="${escapeHTML(list.id)}">${rows}</ol>
						<p class="pl-hint">Arraste <span class="pl-inline-ico">${svg.grip}</span> para mudar a ordem.</p>`
					: `<div class="pl-empty pl-empty-sm">
						<p class="pl-empty-title">Playlist vazia</p>
						<p class="pl-empty-text">Toque em <span class="pl-inline-ico">${svg.plus}</span> ao lado de qualquer música do site para colocá-la aqui.</p>
						<a href="/artistas" class="pl-btn pl-btn-ghost">Explorar artistas</a>
					</div>`
			}
		</div>`;
	};

	const renderLibrary = ({ keepScroll = true } = {}) => {
		const dialog = $("pl-library");
		if (!dialog?.open) return;
		const body = dialog.querySelector("[data-pl-view]");
		// Não refaz a tela enquanto o nome está sendo editado.
		if (body.contains(document.activeElement) && document.activeElement.matches("[data-pl-rename]")) return;
		if (view.tab === "list" && !findList(view.listId)) view = { tab: "lists", listId: null };
		const tab = view.tab === "list" ? "lists" : view.tab;
		dialog.querySelectorAll("[data-pl-tab]").forEach((t) => t.setAttribute("aria-selected", String(t.dataset.plTab === tab)));
		dialog.dataset.playing = String(!!P.cur && isActive());
		const scroll = body.scrollTop;
		body.innerHTML = view.tab === "now" ? nowHTML() : view.tab === "list" ? detailHTML(findList(view.listId)) : listsHTML();
		body.scrollTop = keepScroll ? scroll : 0;
		window.htmx?.process(body);
		paintControls();
		paintProgress();
		applyVolume();
	};

	const openLibrary = (tab = "lists", listId = null) => {
		const dialog = $("pl-library");
		if (!dialog) return;
		confirmDelete = null;
		view = listId ? { tab: "list", listId } : { tab: tab === "now" && P.cur ? "now" : tab, listId: null };
		if (!dialog.open) {
			closeSheets();
			dialog.showModal();
		}
		renderLibrary({ keepScroll: false });
	};

	// ── Seletor "salvar em playlist" ─────────────────────────────────────
	let pick = null; // { songs, name, bulk }

	const pickerRows = () => {
		const ids = pick.songs.map((s) => s.id);
		return lists
			.map((l) => {
				const have = new Set(l.songs.map((s) => s.id));
				const inCount = ids.filter((id) => have.has(id)).length;
				const all = inCount === ids.length;
				let sub = countLabel(l.songs.length);
				if (pick.bulk) sub = all ? "Já tem todas" : inCount ? `${countLabel(l.songs.length)} · +${ids.length - inCount} novas` : `${countLabel(l.songs.length)} · +${ids.length}`;
				return `<li><button type="button" data-pl-pick="${escapeHTML(l.id)}" class="pl-pick-row${all ? " is-on" : ""}" aria-pressed="${all}">
					${mosaic(l, "pl-mosaic-sm")}
					<span class="min-w-0 flex-1"><span class="pl-list-name">${escapeHTML(l.name)}</span><span class="pl-list-count">${sub}</span></span>
					<span class="pl-pick-check">${svg.check}</span>
				</button></li>`;
			})
			.join("");
	};

	const renderPicker = () => {
		const dialog = $("pl-picker");
		if (!dialog?.open || !pick) return;
		const first = pick.songs[0];
		dialog.querySelector("[data-pl-picker-art]").innerHTML = `<span class="cover"><img src="${escapeHTML(first.cover)}" alt="" decoding="async"></span>`;
		dialog.querySelector("[data-pl-picker-sub]").textContent = pick.bulk
			? `${countLabel(pick.songs.length)} de ${pick.name}`
			: `${first.title} · ${first.artist}`;
		dialog.querySelector("#pl-picker-title").textContent = pick.bulk ? "Salvar todas em playlist" : "Salvar em playlist";
		const input = dialog.querySelector(".pl-create-input");
		input.placeholder = pick.bulk ? `Nova: “${pick.name}”` : `Nova playlist`;
		dialog.querySelector("[data-pl-picker-list]").innerHTML = pickerRows();
	};

	const openPicker = (songs, { name = "", bulk = false } = {}) => {
		const clean = uniqueSongs(songs.map(cleanSong));
		if (!clean.length) return;
		const dialog = $("pl-picker");
		if (!dialog) return;
		pick = { songs: clean, name: cleanName(name) || clean[0].artist || "Playlist", bulk };
		closeSheets();
		dialog.querySelector(".pl-create-input").value = "";
		dialog.showModal();
		renderPicker();
		// Sem playlists, o caminho óbvio é criar a primeira.
		if (!lists.length && window.matchMedia("(pointer: fine)").matches) dialog.querySelector(".pl-create-input").focus();
		else dialog.querySelector("[data-pl-close-sheet]")?.focus();
	};

	const flashPick = (id) => {
		const row = $("pl-picker")?.querySelector(`[data-pl-pick="${CSS.escape(id)}"]`);
		row?.classList.add("is-flash");
	};

	const pickList = (id) => {
		const list = findList(id);
		if (!list || !pick) return;
		if (pick.bulk) {
			const added = addSongs(list, pick.songs);
			toast(added ? `${countLabel(added)} em “${list.name}”` : `“${list.name}” já tem todas essas músicas`);
		} else {
			const song = pick.songs[0];
			if (songIn(list, song.id)) {
				const removed = removeSong(list, song.id);
				toast(`Tirada de “${list.name}”`, {
					label: "Desfazer",
					run: () => {
						if (!findList(list.id) || songIn(list, song.id)) return;
						list.songs.splice(Math.min(removed.index, list.songs.length), 0, removed.song);
						saveLists();
						changed();
					},
				});
			} else {
				addSongs(list, [song]);
				toast(`Salva em “${list.name}”`, { label: "Ver", run: () => openLibrary("list", list.id) });
			}
		}
		flashPick(id);
	};

	const closeSheets = () => {
		document.querySelectorAll("#pl-root dialog[open]").forEach((d) => d.close());
	};

	// ── Pintura de estado (sem refazer a marcação) ──────────────────────
	const formatTime = (s) => {
		if (!Number.isFinite(s) || s < 0) return "0:00";
		return `${Math.floor(s / 60)}:${String(Math.floor(s % 60)).padStart(2, "0")}`;
	};

	let seeking = false;
	function paintProgress() {
		const loaded = P.cur && loadedId === P.cur.id;
		const duration = loaded ? audio.duration : NaN;
		const time = loaded ? audio.currentTime : pendingSeek;
		const ratio = Number.isFinite(duration) && duration > 0 ? time / duration : 0;
		document.querySelectorAll("#pl-dock, [data-pl-player]").forEach((el) => el.style.setProperty("--pl-progress", String(ratio)));
		document.querySelectorAll("[data-pl-seek]").forEach((seek) => {
			if (!seeking) seek.value = String(Math.round(ratio * 1000));
			seek.style.setProperty("--pv-progress", String(ratio));
			seek.disabled = !(Number.isFinite(duration) && duration > 0);
		});
		document.querySelectorAll("[data-pl-time-cur]").forEach((t) => (t.textContent = formatTime(time)));
		document.querySelectorAll("[data-pl-time-dur]").forEach((t) => (t.textContent = Number.isFinite(duration) ? formatTime(duration) : "--:--"));
	}

	const repeatLabel = () => ({ off: "Repetir: desligado", all: "Repetir: playlist", one: "Repetir: esta música" })[P.repeat];

	function paintControls() {
		const playing = isActive();
		document.querySelectorAll("#pl-dock, [data-pl-player]").forEach((el) => {
			el.dataset.state = state;
			el.dataset.repeat = P.repeat;
			el.dataset.shuffle = String(P.shuffle);
		});
		document.querySelectorAll('#pl-root [data-pl-action="toggle"]').forEach((b) => b.setAttribute("aria-label", playing ? "Pausar" : "Tocar"));
		document.querySelectorAll('#pl-root [data-pl-action="shuffle"]').forEach((b) => b.setAttribute("aria-pressed", String(P.shuffle)));
		document.querySelectorAll('#pl-root [data-pl-action="repeat"]').forEach((b) => {
			b.setAttribute("aria-pressed", String(P.repeat !== "off"));
			b.setAttribute("aria-label", repeatLabel());
			b.title = repeatLabel();
		});
		document.querySelectorAll("[data-pl-mode-text]").forEach((p) => {
			const parts = [];
			if (P.shuffle) parts.push("Aleatório");
			if (P.repeat === "all") parts.push("Repetindo a playlist");
			if (P.repeat === "one") parts.push("Repetindo esta música");
			p.textContent = parts.join(" · ");
		});
		// Botões de tocar playlist (biblioteca e prateleira) refletem o estado
		// quando a playlist é a carregada.
		document.querySelectorAll("[data-pl-play-list]").forEach((b) => {
			const loaded = b.dataset.plPlayList === P.listId && P.cur;
			b.dataset.state = loaded ? state : "idle";
			const card = b.closest(".pl-card");
			if (card) card.dataset.state = b.dataset.state;
		});
		const dialog = $("pl-library");
		if (dialog) dialog.dataset.playing = String(!!P.cur && playing);
	}

	const renderDock = () => {
		const dock = $("pl-dock");
		if (!dock) return;
		const active = !!P.cur;
		dock.hidden = !active;
		document.documentElement.classList.toggle("pl-has-dock", active);
		if (!active) return;
		const list = currentList();
		const img = dock.querySelector("[data-pl-cover]");
		if (img && img.getAttribute("src") !== P.cur.cover) img.src = P.cur.cover;
		dock.querySelector("[data-pl-title]").textContent = P.cur.title;
		dock.querySelector("[data-pl-sub]").textContent = [P.cur.artist, list?.name].filter(Boolean).join(" · ");
		dock.querySelector('[data-pl-action="expand"]').setAttribute("aria-label", `Abrir player: ${P.cur.title}, de ${P.cur.artist}`);
	};

	// Marca os botões "salvar em playlist" das faixas que já estão em alguma.
	const markButtons = () => {
		const saved = new Set(lists.flatMap((l) => l.songs.map((s) => s.id)));
		document.querySelectorAll("[data-pl-add]").forEach((b) => {
			const on = saved.has(b.dataset.plAdd);
			b.toggleAttribute("data-pl-saved", on);
			const label = b.querySelector(".pl-add-label");
			if (label) label.textContent = on ? "Na playlist" : "Playlist";
		});
	};

	function render() {
		renderDock();
		renderShelves();
		markButtons();
		renderLibrary();
		renderPicker();
		paintControls();
		paintProgress();
	}

	// Depois de qualquer mudança nas playlists: ajusta a fila e repinta.
	function changed() {
		const list = currentList();
		if (P.listId && !list) {
			closePlayer();
			return;
		}
		if (list && P.cur) {
			reconcileOrder(list);
			// A faixa atual saiu da playlist e não está tocando: avança.
			if (!songIn(list, P.cur.id) && !isActive()) {
				if (!list.songs.length) {
					closePlayer();
					return;
				}
				P.cur = songAt(Math.max(P.pos + 1, 0)) || list.songs[0];
				P.pos = P.order.indexOf(P.cur.id);
				pendingSeek = 0;
			}
			savePlayer();
		}
		render();
	}

	// ── Eventos ──────────────────────────────────────────────────────────
	const songFrom = (el) =>
		cleanSong({
			id: el.dataset.plAdd,
			title: el.dataset.plSongTitle,
			artist: el.dataset.plSongArtist,
			cover: el.dataset.plSongCover,
			path: el.dataset.plSongPath,
			artistPath: el.dataset.plSongArtistPath,
		});

	// Captura: roda antes do hx-boost do header (o atalho "Playlists" do menu
	// é um link para /artistas#playlists que, com JS, abre a biblioteca).
	document.addEventListener(
		"click",
		(event) => {
			const opener = event.target.closest("[data-pl-open-library]");
			if (!opener || !$("pl-library") || event.metaKey || event.ctrlKey || event.shiftKey || event.button > 0) return;
			event.preventDefault();
			event.stopPropagation();
			openLibrary(opener.dataset.plOpenLibrary || (P.cur ? "now" : "lists"));
		},
		true,
	);

	document.addEventListener("click", (event) => {
		const t = event.target;
		let el;

		if ((el = t.closest("[data-pl-add]"))) {
			const song = songFrom(el);
			if (song) openPicker([song]);
			return;
		}
		if ((el = t.closest("[data-pl-add-all]"))) {
			const scope = document.querySelector("[data-pl-collect]");
			const songs = scope ? [...scope.querySelectorAll("[data-pl-add]")].map(songFrom) : [];
			if (songs.length) openPicker(songs, { name: el.dataset.plName, bulk: true });
			return;
		}
		if ((el = t.closest("[data-pl-action]"))) {
			const action = el.dataset.plAction;
			if (action === "toggle") toggle();
			else if (action === "next") next();
			else if (action === "prev") prev();
			else if (action === "shuffle") toggleShuffle();
			else if (action === "repeat") cycleRepeat();
			else if (action === "expand") openLibrary("now");
			else if (action === "close") {
				closePlayer();
				if ($("pl-library")?.open) renderLibrary();
			}
			return;
		}
		if ((el = t.closest("[data-pl-tab]"))) {
			confirmDelete = null;
			view = { tab: el.dataset.plTab, listId: null };
			renderLibrary({ keepScroll: false });
			return;
		}
		if ((el = t.closest("[data-pl-new]"))) {
			const list = createList("");
			openLibrary("list", list.id);
			const input = $("pl-library")?.querySelector("[data-pl-rename]");
			if (input) {
				input.focus();
				input.select();
			}
			return;
		}
		if ((el = t.closest("[data-pl-open-list]"))) {
			openLibrary("list", el.dataset.plOpenList);
			return;
		}
		if ((el = t.closest("[data-pl-play-list]"))) {
			const id = el.dataset.plPlayList;
			if (id === P.listId && P.cur) toggle();
			else playList(id);
			return;
		}
		if ((el = t.closest("[data-pl-shuffle-list]"))) {
			playList(el.dataset.plShuffleList, { shuffle: true });
			return;
		}
		if ((el = t.closest("[data-pl-play-at]"))) {
			const id = el.dataset.plPlayAt;
			const listId = el.dataset.plIn || P.listId;
			if (listId === P.listId && P.cur?.id === id) toggle();
			else if (listId === P.listId && P.order.includes(id)) {
				errorStreak = 0;
				loadTrack(songIn(currentList(), id));
			} else playList(listId, { startId: id });
			return;
		}
		if ((el = t.closest("[data-pl-remove]"))) {
			const list = findList(el.dataset.plIn);
			if (!list) return;
			const removed = removeSong(list, el.dataset.plRemove);
			if (removed) {
				toast(`“${removed.song.title}” saiu da playlist`, {
					label: "Desfazer",
					run: () => {
						if (!findList(list.id) || songIn(list, removed.song.id)) return;
						list.songs.splice(Math.min(removed.index, list.songs.length), 0, removed.song);
						saveLists();
						changed();
					},
				});
			}
			return;
		}
		if ((el = t.closest("[data-pl-delete]"))) {
			const id = el.dataset.plDelete;
			if (confirmDelete !== id) {
				confirmDelete = id;
				renderLibrary();
				window.setTimeout(() => {
					if (confirmDelete === id) {
						confirmDelete = null;
						renderLibrary();
					}
				}, 4000);
				return;
			}
			confirmDelete = null;
			const removed = deleteList(id);
			view = { tab: "lists", listId: null };
			renderLibrary({ keepScroll: false });
			if (removed) {
				toast(`Playlist “${removed.list.name}” apagada`, {
					label: "Desfazer",
					run: () => {
						if (findList(removed.list.id)) return;
						lists.splice(Math.min(removed.index, lists.length), 0, removed.list);
						saveLists();
						changed();
					},
				});
			}
			return;
		}
		if ((el = t.closest("[data-pl-pick]"))) {
			pickList(el.dataset.plPick);
			return;
		}
		if ((el = t.closest("[data-pl-close-sheet]"))) {
			el.closest("dialog")?.close();
			return;
		}
		// Link dentro de uma folha (página da música/artista): fecha antes de
		// navegar.
		if ((el = t.closest("#pl-root dialog a[href]"))) {
			el.closest("dialog")?.close();
			return;
		}
		// Clique no fundo escurecido fecha a folha.
		if (t instanceof HTMLDialogElement && t.closest("#pl-root")) t.close();
	});

	// Criar playlist pelo seletor (com a faixa — ou as faixas — já dentro).
	document.addEventListener(
		"submit",
		(event) => {
			const form = event.target.closest("[data-pl-create-form]");
			if (!form) return;
			event.preventDefault();
			event.stopPropagation();
			if (!pick) return;
			const input = form.querySelector("input");
			const name = cleanName(input.value) || (pick.bulk ? pick.name : defaultName());
			const list = createList(name, pick.songs);
			input.value = "";
			input.blur();
			toast(`Playlist “${list.name}” criada com ${countLabel(list.songs.length)}`, { label: "Ver", run: () => openLibrary("list", list.id) });
			flashPick(list.id);
		},
		true,
	);

	// Renomear: salva ao sair do campo ou com Enter.
	document.addEventListener("change", (event) => {
		const input = event.target.closest?.("[data-pl-rename]");
		if (!input) return;
		const list = findList(input.dataset.plRename);
		if (!list) return;
		if (!renameList(list, input.value)) input.value = list.name;
	});
	document.addEventListener("keydown", (event) => {
		const input = event.target.closest?.("[data-pl-rename]");
		if (input && event.key === "Enter") {
			event.preventDefault();
			input.blur();
			return;
		}
		// Reordenar pelo teclado: setas no puxador.
		const handle = event.target.closest?.("[data-pl-drag]");
		if (handle && (event.key === "ArrowUp" || event.key === "ArrowDown")) {
			event.preventDefault();
			const list = findList(handle.closest("[data-pl-sortable]")?.dataset.plSortable);
			const from = Number(handle.closest("[data-pl-row]")?.dataset.plRow);
			if (!list || !Number.isInteger(from)) return;
			const to = from + (event.key === "ArrowUp" ? -1 : 1);
			if (to < 0 || to >= list.songs.length) return;
			moveSong(list, from, to);
			$("pl-library")?.querySelector(`[data-pl-row="${to}"] [data-pl-drag]`)?.focus();
		}
	});
	document.addEventListener("focusout", (event) => {
		// Depois de renomear, a tela pode ter ficado para trás (renderLibrary
		// não refaz durante a edição).
		if (event.target.closest?.("[data-pl-rename]")) window.setTimeout(() => renderLibrary(), 0);
	});

	// Seek e volume do player expandido.
	document.addEventListener("input", (event) => {
		const seek = event.target.closest?.("[data-pl-seek]");
		if (seek) {
			seeking = true;
			const ratio = Number(seek.value) / 1000;
			seek.style.setProperty("--pv-progress", String(ratio));
			document.querySelectorAll("[data-pl-time-cur]").forEach((t) => (t.textContent = formatTime(ratio * audio.duration)));
			return;
		}
		const vol = event.target.closest?.("[data-pl-volume]");
		if (vol) {
			const v = Math.min(Math.max(Number(vol.value), 0), 1);
			localStorage.setItem(VOLUME_KEY, String(v));
			applyVolume(v, vol);
			window.dispatchEvent(new CustomEvent("sdm:volume", { detail: { volume: v, source: "playlist" } }));
		}
	});
	document.addEventListener("change", (event) => {
		const seek = event.target.closest?.("[data-pl-seek]");
		if (!seek) return;
		seeking = false;
		if (P.cur && loadedId === P.cur.id && Number.isFinite(audio.duration)) {
			audio.currentTime = (Number(seek.value) / 1000) * audio.duration;
		}
	});

	// Arrastar para reordenar (mouse e toque) pelo puxador de cada linha.
	let drag = null;
	document.addEventListener("pointerdown", (event) => {
		const handle = event.target.closest?.("[data-pl-drag]");
		if (!handle || event.button > 0) return;
		const row = handle.closest("[data-pl-row]");
		const ol = row?.parentElement;
		if (!row || !ol) return;
		event.preventDefault();
		const rows = [...ol.children];
		drag = { handle, row, rows, from: rows.indexOf(row), to: rows.indexOf(row), startY: event.clientY, h: row.getBoundingClientRect().height };
		try {
			handle.setPointerCapture(event.pointerId);
		} catch {}
		row.classList.add("is-dragging");
		ol.classList.add("is-sorting");
	});
	document.addEventListener("pointermove", (event) => {
		if (!drag) return;
		const dy = event.clientY - drag.startY;
		const n = drag.rows.length;
		drag.to = Math.min(Math.max(drag.from + Math.round(dy / drag.h), 0), n - 1);
		drag.row.style.transform = `translateY(${dy}px)`;
		drag.rows.forEach((r, i) => {
			if (r === drag.row) return;
			let shift = 0;
			if (drag.from < i && i <= drag.to) shift = -drag.h;
			else if (drag.to <= i && i < drag.from) shift = drag.h;
			r.style.transform = shift ? `translateY(${shift}px)` : "";
		});
	});
	const endDrag = () => {
		if (!drag) return;
		const { row, rows, from, to } = drag;
		const ol = row.parentElement;
		drag = null;
		rows.forEach((r) => (r.style.transform = ""));
		row.classList.remove("is-dragging");
		ol?.classList.remove("is-sorting");
		const list = findList(ol?.dataset.plSortable);
		if (list && from !== to) moveSong(list, from, to);
	};
	document.addEventListener("pointerup", endDrag);
	document.addEventListener("pointercancel", endDrag);

	// Navegação via hx-boost (o <main> mudou): monta a prateleira e marca os
	// botões da página nova. Sem o #pl-root (página sem player), não deixamos
	// áudio tocando sem controle na tela.
	const afterNavigation = (event) => {
		const target = event?.detail?.target;
		if (target && target !== document.body && target.id !== "main-content" && !target.contains?.($("main-content"))) return;
		if (!$("pl-root") && !audio.paused) audio.pause();
		render();
	};
	document.addEventListener("htmx:afterSettle", afterNavigation);
	document.addEventListener("htmx:historyRestore", () => render());

	// O <dialog> nativo fecha com Esc; ao fechar, solta o estado de exclusão.
	document.addEventListener(
		"close",
		(event) => {
			if (event.target?.id === "pl-library") confirmDelete = null;
			if (event.target?.id === "pl-picker") pick = null;
		},
		true,
	);

	restorePlayer();
	applyVolume();
	window.sdmPlaylists = { open: openLibrary, play: playList, render, toast };
	render();
})();
