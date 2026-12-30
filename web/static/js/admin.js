// Reexecutado a cada troca via hx-boost (navegação e envio de formulários do
// painel trocam o <body>, e este <script> vem junto): os listeners são todos
// delegados em document/body, então basta registrá-los uma vez.
(() => {
	if (window.sdmAdminInit) {
		return;
	}
	window.sdmAdminInit = true;

	// Botão "limpar" dentro dos campos de busca: esvazia o input e dispara
	// "input" para o htmx refazer a busca, devolvendo o foco ao campo.
	document.addEventListener("click", (evt) => {
		const btn = evt.target.closest("[data-search-clear]");
		if (!btn) {
			return;
		}
		const input = btn.parentElement.querySelector("input");
		if (!input) {
			return;
		}
		input.value = "";
		input.dispatchEvent(new Event("input", { bubbles: true }));
		input.focus();
	});

	// Envio de música: recusa outros tipos e arquivos grandes antes de subir
	// (o "accept" do input é só uma sugestão; o servidor valida de novo).
	document.addEventListener("change", (evt) => {
		const input = evt.target.closest?.("input[data-audio-max-mb]");
		if (!input) {
			return;
		}
		const file = input.files[0];
		const maxMB = Number(input.dataset.audioMaxMb);
		let error = "";
		if (file && !/\.(mp3|ogg|oga)$/i.test(file.name)) {
			error = "Escolha um arquivo MP3 ou OGG.";
		} else if (file && file.size >= maxMB * 1024 * 1024) {
			error = `Arquivo grande demais (máx. ${maxMB}MB).`;
		}
		input.setCustomValidity(error);
		if (error) {
			input.reportValidity();
		}
	});

	// Substitui o confirm() nativo do navegador por um <dialog> estilizado
	// (ver #confirm-dialog em pages/admin/shell.templ) para qualquer elemento
	// com hx-confirm no painel admin.
	document.body.addEventListener("htmx:confirm", (evt) => {
		if (!evt.detail.question) {
			return;
		}
		evt.preventDefault();

		const dialog = document.getElementById("confirm-dialog");
		if (!dialog) {
			evt.detail.issueRequest(true);
			return;
		}
		document.getElementById("confirm-dialog-text").textContent = evt.detail.question;

		const yesBtn = dialog.querySelector("[data-confirm-yes]");
		const noBtn = dialog.querySelector("[data-confirm-no]");

		const onYes = () => dialog.close("yes");
		const onNo = () => dialog.close("no");
		const onClose = () => {
			yesBtn.removeEventListener("click", onYes);
			noBtn.removeEventListener("click", onNo);
			if (dialog.returnValue === "yes") {
				evt.detail.issueRequest(true);
			}
		};

		const onBackdropClick = (e) => {
			if (e.target === dialog) {
				dialog.close("no");
			}
		};

		yesBtn.addEventListener("click", onYes);
		noBtn.addEventListener("click", onNo);
		dialog.addEventListener("click", onBackdropClick);
		dialog.addEventListener(
			"close",
			() => {
				dialog.removeEventListener("click", onBackdropClick);
				onClose();
			},
			{ once: true },
		);

		dialog.showModal();
	});

	// Modal de edição de música (ver #song-edit-dialog em pages/admin/shell.templ
	// e SongEditFields em pages/admin/songs.templ): abre quando o htmx termina
	// de trocar o conteúdo do diálogo (clique em "Editar" na lista) e fecha no
	// clique fora/botão de fechar ou quando o servidor confirma o salvamento
	// (evento "songSaved", disparado via header HX-Trigger).
	// O <dialog> é recriado a cada troca de <body>, por isso é buscado na hora.
	(() => {
		const songDialog = () => document.getElementById("song-edit-dialog");

		document.body.addEventListener("htmx:afterSwap", (evt) => {
			if (evt.detail.target && evt.detail.target.id === "song-edit-dialog-content") {
				songDialog()?.showModal();
			}
		});

		document.addEventListener("click", (evt) => {
			const dialog = songDialog();
			if (!dialog || !dialog.contains(evt.target)) {
				return;
			}
			if (evt.target === dialog || evt.target.closest("[data-modal-close]")) {
				dialog.close();
			}
		});

		document.body.addEventListener("songSaved", () => {
			songDialog()?.close();
		});
	})();

	// Lista de músicas (/admin/musicas): guarda ordenação, página e registros
	// por página em localStorage a cada atualização da tabela (estado lido de
	// #songs-state, ver SongsTable em pages/admin/songs.templ) e, ao abrir a
	// página sem parâmetros na URL, recarrega a tabela com o estado salvo.
	(() => {
		const KEY = "sdm.admin.songs";
		const FIELDS = { per_page: "perPage", page: "page", sort: "sort", dir: "dir" };

		const readState = () => {
			const el = document.getElementById("songs-state");
			if (!el) {
				return null;
			}
			const state = {};
			for (const [param, prop] of Object.entries(FIELDS)) {
				state[param] = el.dataset[prop] ?? "";
			}
			return state;
		};

		const save = () => {
			const state = readState();
			if (!state) {
				return;
			}
			try {
				localStorage.setItem(KEY, JSON.stringify(state));
			} catch {
				// localStorage indisponível (modo privado etc.): só não persiste.
			}
		};

		const restore = () => {
			const table = document.getElementById("songs-table");
			if (!table || table.dataset.restored) {
				return;
			}
			table.dataset.restored = "1";
			if (location.search) {
				save();
				return;
			}
			let saved;
			try {
				saved = JSON.parse(localStorage.getItem(KEY) || "null");
			} catch {
				saved = null;
			}
			const current = readState();
			if (!saved || !current) {
				save();
				return;
			}
			const params = new URLSearchParams();
			let differs = false;
			for (const param of Object.keys(FIELDS)) {
				const value = String(saved[param] ?? "");
				if (value === "") {
					continue;
				}
				params.set(param, value);
				differs ||= value !== current[param];
			}
			if (differs && window.htmx) {
				htmx.ajax("GET", `/admin/musicas?${params}`, { target: "#songs-table" });
			}
		};

		document.body.addEventListener("htmx:afterSwap", (evt) => {
			if (evt.detail.target && evt.detail.target.id === "songs-table") {
				save();
			}
		});
		// Carga inicial e navegação via hx-boost (troca do <body>).
		document.body.addEventListener("htmx:load", restore);
		restore();
	})();

	// O <input type="file"> da capa fica escondido (sr-only) atrás de um botão
	// estilizado; mostra o nome do arquivo escolhido logo abaixo para dar
	// retorno antes de clicar em "Enviar capa".
	document.addEventListener("change", (evt) => {
		const input = evt.target;
		if (!(input instanceof HTMLInputElement) || !input.matches("[data-cover-input]")) {
			return;
		}
		const name = input.closest("section")?.querySelector("[data-cover-name]");
		if (!name) {
			return;
		}
		const file = input.files && input.files[0];
		name.textContent = file ? `Selecionado: ${file.name}` : "";
		name.classList.toggle("hidden", !file);
	});

	// --- Edição direta na tabela de músicas (/admin/musicas) -------------
	// Ver SongsTable/songEditable/songCoverPreview/songPickTemplates em
	// pages/admin/songs.templ e handleAdminSongField/handleAdminSongAudio em
	// api/internal/httpserver/admin.go.

	const getCookie = (name) => {
		const m = document.cookie.match(new RegExp(`(?:^|; )${name}=([^;]*)`));
		return m ? decodeURIComponent(m[1]) : "";
	};

	// Aviso discreto no canto da tela (erros de salvamento).
	const toast = (message, kind = "error") => {
		let box = document.getElementById("admin-toasts");
		if (!box) {
			box = document.createElement("div");
			box.id = "admin-toasts";
			box.setAttribute("role", "status");
			box.setAttribute("aria-live", "polite");
			box.className = "pointer-events-none fixed inset-x-0 bottom-4 z-[120] flex flex-col items-center gap-2 px-4";
			document.body.append(box);
		}
		const el = document.createElement("div");
		el.className = `pointer-events-auto rounded-lg px-3.5 py-2 text-sm shadow-xl ring-1 backdrop-blur transition duration-300 ${
			kind === "error" ? "bg-red-950/90 text-red-100 ring-red-500/30" : "bg-surface-raised/95 text-neutral-100 ring-white/10"
		}`;
		el.textContent = message;
		box.append(el);
		setTimeout(() => {
			el.style.opacity = "0";
			setTimeout(() => el.remove(), 300);
		}, 3200);
	};

	// "Tocar agora" (form com hx-swap="none"): sem isto, uma falha — API sem
	// falar com o Liquidsoap, sessão/CSRF expirados, música removida — passava
	// em silêncio. Mostra a mensagem do servidor quando for texto curto.
	const songPlayErrorMessage = (xhr) => {
		const text = (xhr?.responseText ?? "").trim();
		if (xhr?.status === 404) {
			return "Música não encontrada.";
		}
		if (text && text.length <= 120 && !text.startsWith("<")) {
			return `Não foi possível tocar agora: ${text}.`;
		}
		return "Não foi possível tocar agora.";
	};
	document.body.addEventListener("htmx:responseError", (evt) => {
		if (evt.detail.elt?.closest?.("[data-song-play]")) {
			toast(songPlayErrorMessage(evt.detail.xhr));
		}
	});
	// Sucesso (204): a música foi para a cabeça da fila e o Liquidsoap já
	// pulou a faixa atual — o "tocando agora" só muda quando ela entrar no ar.
	document.body.addEventListener("htmx:afterRequest", (evt) => {
		if (evt.detail.successful && evt.detail.elt?.closest?.("[data-song-play]")) {
			toast("Música agendada, entra no ar em instantes.", "info");
		}
	});
	document.body.addEventListener("htmx:sendError", (evt) => {
		if (evt.detail.elt?.closest?.("[data-song-play]")) {
			toast("Não foi possível tocar agora: sem conexão com o servidor.");
		}
	});

	// Papel em /admin/usuarios: a resposta não troca nada na página.
	document.body.addEventListener("htmx:afterRequest", (evt) => {
		if (!evt.detail.elt?.matches?.("[data-role-form]")) {
			return;
		}
		if (evt.detail.successful) {
			toast("Papel atualizado.", "info");
			return;
		}
		const text = (evt.detail.xhr?.responseText || "").trim();
		toast(text && text.length <= 160 && !text.startsWith("<") ? text : "Não foi possível salvar o papel.");
	});

	// Formulários de arquivo (envios, vinhetas, banners): numa resposta de erro
	// o htmx não troca nada na página, e a falha passaria em silêncio. O 413
	// costuma vir do Nginx (client_max_body_size), antes de chegar à API.
	const uploadForm = (evt) => evt.detail.elt?.closest?.('form[enctype="multipart/form-data"]');
	document.body.addEventListener("htmx:responseError", (evt) => {
		if (!uploadForm(evt)) {
			return;
		}
		const status = evt.detail.xhr.status;
		toast(status === 413
			? "Envio recusado: arquivo maior que o limite do servidor."
			: `Não foi possível enviar o arquivo (erro ${status}).`);
	});
	document.body.addEventListener("htmx:sendError", (evt) => {
		if (uploadForm(evt)) {
			toast("Não foi possível enviar o arquivo: a conexão falhou.");
		}
	});

	// Envia uma alteração de campo. Pedidos idênticos (mesma música, mesmo
	// campo, mesmo valor) já em andamento são reaproveitados em vez de
	// repetidos; um valor novo para o mesmo campo espera o anterior terminar,
	// para que as respostas nunca cheguem fora de ordem.
	const inflight = new Map();
	const saveSongField = (id, field, value) => {
		const key = `${id}:${field}`;
		const prev = inflight.get(key);
		if (prev && prev.value === value) {
			return prev.promise;
		}
		const run = async () => {
			const body = new URLSearchParams({ field, value });
			const res = await fetch(`/admin/musicas/${id}/campo`, {
				method: "POST",
				headers: { "X-CSRF-Token": getCookie("sdm_csrf") },
				body,
				credentials: "same-origin",
			});
			let data = null;
			try {
				data = await res.json();
			} catch {
				data = null;
			}
			if (!res.ok) {
				throw new Error(data?.error || "Não foi possível salvar.");
			}
			return data;
		};
		const promise = (prev ? prev.promise.catch(() => {}).then(run) : run()).finally(() => {
			if (inflight.get(key)?.promise === promise) {
				inflight.delete(key);
			}
		});
		inflight.set(key, { value, promise });
		return promise;
	};

	const swapTone = (el, tone) => {
		const old = el.dataset.tone || "";
		old.split(/\s+/).filter(Boolean).forEach((c) => el.classList.remove(c));
		tone.split(/\s+/).filter(Boolean).forEach((c) => el.classList.add(c));
		el.dataset.tone = tone;
	};

	// Aplica a resposta do servidor em todas as cópias dos campos da linha
	// (o artista aparece duas vezes: coluna própria e linha do celular).
	const applySong = (row, song) => {
		row.querySelectorAll("[data-song-edit]").forEach((el) => {
			const v = song[el.dataset.songEdit];
			if (v === undefined || el === document.activeElement) {
				return;
			}
			el.textContent = v;
			el.title = v;
		});
		row.querySelectorAll("[data-song-pick]").forEach((btn) => {
			const field = btn.dataset.songPick;
			const value = song[field];
			if (value === undefined) {
				return;
			}
			const opt = document.getElementById(`song-pick-${field}`)?.content.querySelector(`[data-value="${CSS.escape(value)}"]`);
			btn.dataset.value = value;
			btn.querySelector("[data-pick-label]").textContent = opt?.dataset.label ?? value;
			if (opt?.dataset.title) {
				btn.title = opt.dataset.title;
			}
			if (opt) {
				swapTone(btn, opt.dataset.tone);
			}
			const title = song.title ?? "";
			btn.setAttribute("aria-label", `${field === "genre" ? "Gênero" : "Rotação"} de ${title}: ${opt?.dataset.label ?? value}`);
		});
	};

	// ---- Título/artista editáveis (contenteditable) ----
	const normalize = (text) => text.replace(/\s+/g, " ").trim();

	document.addEventListener("focusin", (evt) => {
		const el = evt.target.closest?.("[data-song-edit]");
		if (el && el.dataset.original === undefined) {
			el.dataset.original = el.textContent;
			delete el.dataset.error;
		}
	});

	document.addEventListener("keydown", (evt) => {
		const el = evt.target.closest?.("[data-song-edit]");
		if (!el) {
			return;
		}
		if (evt.key === "Enter") {
			evt.preventDefault();
			el.blur();
		} else if (evt.key === "Escape") {
			evt.preventDefault();
			el.textContent = el.dataset.original ?? el.textContent;
			el.blur();
		}
	});

	// Só texto puro ao colar (navegadores sem contenteditable="plaintext-only").
	document.addEventListener("paste", (evt) => {
		const el = evt.target.closest?.("[data-song-edit]");
		if (!el) {
			return;
		}
		evt.preventDefault();
		const text = normalize(evt.clipboardData?.getData("text/plain") ?? "");
		document.execCommand("insertText", false, text);
	});

	document.addEventListener("focusout", async (evt) => {
		const el = evt.target.closest?.("[data-song-edit]");
		if (!el || el.dataset.saving) {
			return;
		}
		const row = el.closest("[data-song-id]");
		const original = el.dataset.original ?? "";
		delete el.dataset.original;
		el.scrollLeft = 0;
		const value = normalize(el.textContent);
		if (!row || value === normalize(original)) {
			el.textContent = original;
			return;
		}
		if (value === "") {
			el.textContent = original;
			toast("O campo não pode ficar vazio.");
			return;
		}
		el.textContent = value;
		el.dataset.saving = "1";
		el.setAttribute("contenteditable", "false");
		try {
			const song = await saveSongField(row.dataset.songId, el.dataset.songEdit, value);
			applySong(row, song);
			el.textContent = song[el.dataset.songEdit];
			el.title = song[el.dataset.songEdit];
		} catch (err) {
			el.textContent = original;
			el.dataset.error = "1";
			setTimeout(() => delete el.dataset.error, 2000);
			toast(err.message);
		} finally {
			delete el.dataset.saving;
			el.setAttribute("contenteditable", "plaintext-only");
		}
	});

	// ---- Menus de gênero/rotação ----
	// Um único menu flutuante preso ao <body> com position: fixed e z-index
	// alto: nunca é cortado pelo overflow da tabela nem fica por baixo de
	// outros elementos. Abre para cima quando não cabe abaixo do botão.
	let menu = null;
	let menuFor = null;

	const closeMenu = (focusBack = false) => {
		if (!menu) {
			return;
		}
		const btn = menuFor;
		menu.remove();
		menu = null;
		menuFor = null;
		if (btn) {
			btn.setAttribute("aria-expanded", "false");
			if (focusBack && btn.isConnected) {
				btn.focus();
			}
		}
	};

	const placeMenu = () => {
		if (!menu || !menuFor) {
			return;
		}
		const r = menuFor.getBoundingClientRect();
		const gap = 6;
		const mh = menu.offsetHeight;
		const mw = menu.offsetWidth;
		const below = window.innerHeight - r.bottom - gap;
		const top = below >= mh || r.top < mh + gap ? Math.min(r.bottom + gap, window.innerHeight - mh - 8) : r.top - gap - mh;
		const left = Math.max(8, Math.min(r.left, window.innerWidth - mw - 8));
		menu.style.top = `${Math.max(8, top)}px`;
		menu.style.left = `${left}px`;
	};

	const openMenu = (btn) => {
		const tpl = document.getElementById(`song-pick-${btn.dataset.songPick}`);
		if (!tpl) {
			return;
		}
		closeMenu();
		menu = document.createElement("div");
		menu.setAttribute("role", "listbox");
		menu.setAttribute("aria-label", btn.dataset.songPick === "genre" ? "Gênero" : "Rotação");
		menu.className =
			"fixed z-[110] min-w-44 rounded-xl border border-white/10 bg-surface-raised/95 p-1 shadow-2xl shadow-black/60 ring-1 ring-black/20 backdrop-blur-md origin-top animate-[song-pick-in_120ms_ease-out]";
		menu.append(tpl.content.cloneNode(true));
		menu.querySelectorAll("[data-value]").forEach((opt) => {
			opt.setAttribute("aria-selected", String(opt.dataset.value === btn.dataset.value));
			opt.tabIndex = -1;
		});
		menuFor = btn;
		btn.setAttribute("aria-expanded", "true");
		document.body.append(menu);
		placeMenu();
		(menu.querySelector('[aria-selected="true"]') || menu.querySelector("[data-value]"))?.focus({ preventScroll: true });
	};

	const pick = async (btn, value) => {
		closeMenu(true);
		if (!btn || btn.dataset.saving || value === btn.dataset.value) {
			return;
		}
		const row = btn.closest("[data-song-id]");
		if (!row) {
			return;
		}
		const field = btn.dataset.songPick;
		const previous = { [field]: btn.dataset.value };
		// Otimista: mostra o novo valor já; volta ao anterior se falhar.
		applySong(row, { [field]: value, title: row.querySelector('[data-song-edit="title"]')?.textContent ?? "" });
		btn.dataset.saving = "1";
		try {
			applySong(row, await saveSongField(row.dataset.songId, field, value));
		} catch (err) {
			applySong(row, { ...previous, title: row.querySelector('[data-song-edit="title"]')?.textContent ?? "" });
			toast(err.message);
		} finally {
			delete btn.dataset.saving;
		}
	};

	document.addEventListener("click", (evt) => {
		const opt = evt.target.closest?.("[role=listbox] [data-value]");
		if (opt && menu?.contains(opt)) {
			pick(menuFor, opt.dataset.value);
			return;
		}
		const btn = evt.target.closest?.("[data-song-pick]");
		if (btn) {
			if (menuFor === btn) {
				closeMenu();
			} else if (!btn.dataset.saving) {
				openMenu(btn);
			}
			return;
		}
		if (menu && !menu.contains(evt.target)) {
			closeMenu();
		}
	});

	document.addEventListener("keydown", (evt) => {
		if (!menu) {
			return;
		}
		const items = [...menu.querySelectorAll("[data-value]")];
		const i = items.indexOf(document.activeElement);
		if (evt.key === "Escape") {
			evt.preventDefault();
			closeMenu(true);
		} else if (evt.key === "ArrowDown" || evt.key === "ArrowUp") {
			evt.preventDefault();
			const next = evt.key === "ArrowDown" ? (i + 1) % items.length : (i - 1 + items.length) % items.length;
			items[next]?.focus();
		} else if (evt.key === "Home" || evt.key === "End") {
			evt.preventDefault();
			items[evt.key === "Home" ? 0 : items.length - 1]?.focus();
		} else if (evt.key === "Tab") {
			closeMenu();
		}
	});

	// Rolar a página/tabela ou redimensionar reposiciona o menu; se o botão
	// sair da tela (ou for removido por uma troca da tabela), fecha.
	const followMenu = () => {
		if (!menu) {
			return;
		}
		if (!menuFor?.isConnected) {
			closeMenu();
			return;
		}
		const r = menuFor.getBoundingClientRect();
		if (r.bottom < 0 || r.top > window.innerHeight) {
			closeMenu();
			return;
		}
		placeMenu();
	};
	window.addEventListener("scroll", followMenu, { capture: true, passive: true });
	window.addEventListener("resize", followMenu, { passive: true });

	// ---- Prévia de áudio (só para quem clicou) ----
	const preview = { audio: null, src: "", raf: 0 };

	const previewButtons = () => (preview.src ? document.querySelectorAll(`[data-song-preview="${CSS.escape(preview.src)}"]`) : []);

	const paintPreview = () => {
		const a = preview.audio;
		const playing = !!a && !a.paused;
		const loading = !!a && !a.paused && a.readyState < 3;
		document.querySelectorAll("[data-song-preview]").forEach((btn) => {
			const mine = btn.dataset.songPreview === preview.src && !!a;
			const active = mine && playing;
			btn.setAttribute("aria-pressed", String(mine && (playing || a.currentTime > 0)));
			btn.querySelector("[data-icon-play]")?.classList.toggle("hidden", active);
			btn.querySelector("[data-icon-pause]")?.classList.toggle("hidden", !active || (mine && loading));
			btn.querySelector("[data-icon-loading]")?.classList.toggle("hidden", !(mine && loading));
			const row = btn.closest("[data-song-id]");
			if (row) {
				row.toggleAttribute("data-previewing", mine);
			}
			const bar = btn.querySelector("[data-preview-progress]");
			if (bar && !mine) {
				bar.style.transform = "";
			}
		});
	};

	const tick = () => {
		const a = preview.audio;
		if (a && a.duration) {
			const pct = Math.min(1, a.currentTime / a.duration);
			previewButtons().forEach((btn) => {
				const bar = btn.querySelector("[data-preview-progress]");
				if (bar) {
					bar.style.transform = `scaleX(${pct})`;
				}
			});
		}
		preview.raf = a && !a.paused ? requestAnimationFrame(tick) : 0;
	};

	const stopPreview = () => {
		if (preview.audio) {
			preview.audio.pause();
			preview.audio.removeAttribute("src");
			preview.audio.load();
		}
		cancelAnimationFrame(preview.raf);
		preview.raf = 0;
		preview.audio = null;
		paintPreview();
		preview.src = "";
	};

	// A rádio e a prévia não tocam juntas: dar play na prévia pausa o player
	// do site, e dar play no player encerra a prévia.
	const pauseRadio = () => {
		const radio = document.querySelector("[data-player-audio]");
		if (radio && !radio.paused) {
			document.querySelector("[data-player] [data-player-toggle]")?.click();
		}
	};
	document.addEventListener(
		"play",
		(evt) => {
			if (evt.target instanceof HTMLMediaElement && evt.target !== preview.audio && evt.target.matches("[data-player-audio]")) {
				stopPreview();
			}
		},
		true,
	);

	// A prévia obedece ao volume e ao mudo do player da rádio (o <audio> do
	// player é a fonte da verdade; player.js já aplica nele o volume salvo
	// em localStorage). "volumechange" não borbulha, daí o capture: mexer no
	// slider ou no mudo durante a prévia ajusta o som na hora.
	const syncPreviewVolume = () => {
		const a = preview.audio;
		if (!a) {
			return;
		}
		const radio = document.querySelector("[data-player-audio]");
		if (radio) {
			a.volume = radio.volume;
			a.muted = radio.muted;
			return;
		}
		const raw = localStorage.getItem("sdm-volume");
		const stored = raw === null ? NaN : Number(raw);
		if (Number.isFinite(stored) && stored >= 0 && stored <= 1) {
			a.volume = stored;
		}
	};
	document.addEventListener(
		"volumechange",
		(evt) => {
			if (evt.target instanceof HTMLMediaElement && evt.target.matches("[data-player-audio]")) {
				syncPreviewVolume();
			}
		},
		true,
	);

	document.addEventListener("click", (evt) => {
		const btn = evt.target.closest?.("[data-song-preview]");
		if (!btn) {
			return;
		}
		evt.preventDefault();
		const src = btn.dataset.songPreview;
		if (preview.audio && preview.src === src) {
			if (preview.audio.paused) {
				pauseRadio();
				preview.audio.play().catch(() => {});
			} else {
				preview.audio.pause();
			}
			return;
		}
		stopPreview();
		pauseRadio();
		const a = new Audio();
		a.preload = "auto";
		preview.audio = a;
		preview.src = src;
		syncPreviewVolume();
		for (const ev of ["play", "playing", "pause", "waiting", "canplay"]) {
			a.addEventListener(ev, () => {
				if (preview.audio !== a) {
					return;
				}
				paintPreview();
				if (ev === "playing" && !preview.raf) {
					preview.raf = requestAnimationFrame(tick);
				}
			});
		}
		a.addEventListener("ended", () => preview.audio === a && stopPreview());
		a.addEventListener("error", () => {
			if (preview.audio === a) {
				stopPreview();
				toast("Não foi possível tocar a prévia.");
			}
		});
		a.src = src;
		a.play().catch((err) => {
			if (preview.audio === a && err?.name !== "AbortError") {
				stopPreview();
				toast("Não foi possível tocar a prévia.");
			}
		});
		paintPreview();
	});

	// A tabela é trocada pelo htmx (busca, paginação, ordenação, modal): a
	// prévia continua tocando e o estado é reaplicado aos botões novos. Ao
	// sair da tela de músicas (navegação do painel), a prévia para.
	document.body.addEventListener("htmx:afterSwap", () => {
		if (menu && !menuFor?.isConnected) {
			closeMenu();
		}
		if (!preview.audio) {
			return;
		}
		if (!document.getElementById("songs-table")) {
			stopPreview();
			return;
		}
		paintPreview();
	});

	// ---- Lista de músicas em tempo real (SSE) ----
	// O servidor só avisa que algo mudou (música nova, edição, faixa no ar —
	// ver songs_live.go); a tabela é recarregada na mesma busca, página e
	// ordenação (data-url de #songs-state).
	(() => {
		let source = null;
		let retryTimer = 0;
		let retryDelay = 2000;
		let refreshTimer = 0;
		let refreshing = false;
		let again = false;

		const songsTable = () => document.getElementById("songs-table");

		// Não troca a tabela debaixo de quem está editando um campo, com um
		// menu aberto, usando o teclado nela ou com um pedido em andamento.
		const busy = (table) =>
			!!menu ||
			table.matches(".htmx-request") ||
			!!table.querySelector(":focus-visible, [data-song-edit]:focus, input:focus, select:focus, [data-saving], .htmx-request");

		const later = () => {
			clearTimeout(refreshTimer);
			refreshTimer = setTimeout(refresh, 1500);
		};

		async function refresh() {
			clearTimeout(refreshTimer);
			const table = songsTable();
			if (!table) {
				return;
			}
			if (refreshing) {
				again = true;
				return;
			}
			if (busy(table)) {
				later();
				return;
			}
			refreshing = true;
			const state = document.getElementById("songs-state");
			try {
				const res = await fetch(state.dataset.url, { headers: { "HX-Request": "true" }, cache: "no-store" });
				if (!res.ok || res.redirected) {
					return;
				}
				const html = await res.text();
				// Busca, página ou ordenação trocada nesse meio-tempo: a
				// tabela já veio atualizada.
				if (!state.isConnected) {
					return;
				}
				if (busy(table)) {
					again = true;
					return;
				}
				if (state._html === html) {
					return;
				}
				const scroll = table.querySelector(".overflow-x-auto")?.scrollLeft || 0;
				table.innerHTML = html;
				document.getElementById("songs-state")._html = html;
				window.htmx?.process(table);
				window.sdmUpdateRelativeTimes?.();
				const box = table.querySelector(".overflow-x-auto");
				if (box) {
					box.scrollLeft = scroll;
				}
				if (preview.audio) {
					paintPreview();
				}
			} catch {
				// Sem rede: ao reconectar, a tabela é atualizada.
			} finally {
				refreshing = false;
				if (again) {
					again = false;
					later();
				}
			}
		}

		const disconnect = () => {
			clearTimeout(retryTimer);
			clearTimeout(refreshTimer);
			source?.close();
			source = null;
		};

		const connect = () => {
			disconnect();
			const url = songsTable()?.dataset.events;
			// Aba oculta não consome a VPS; ao voltar, reconecta e atualiza.
			if (!url || document.hidden) {
				return;
			}
			const es = new EventSource(url);
			source = es;
			es.onopen = () => {
				retryDelay = 2000;
				refresh();
			};
			es.addEventListener("musicas", refresh);
			es.onerror = () => {
				// Resposta de erro (ex.: 502 no deploy) encerra o EventSource de vez.
				if (source === es && es.readyState === EventSource.CLOSED) {
					clearTimeout(retryTimer);
					retryTimer = setTimeout(connect, retryDelay);
					retryDelay = Math.min(retryDelay * 2, 60000);
				}
			};
		};

		connect();
		document.addEventListener("visibilitychange", connect);
		// Navegação via hx-boost: entra ou sai da tela de músicas.
		document.addEventListener("htmx:afterSettle", () => {
			if (!songsTable()) {
				disconnect();
			} else if (!source) {
				connect();
			}
		});
	})();
})();
