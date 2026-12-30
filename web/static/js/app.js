// Telas do app instalável (/app, ver templates/app.templ).
//
// O áudio, a reconexão, a tela de bloqueio e a sincronização da faixa são os
// mesmos do site: player.js controla o [data-player] e mantém #now-playing
// (aqui oculto) em dia via SSE. Este arquivo só espelha esse estado na tela
// grande e no mini player, e cuida das abas, das rádios e dos votos.
(() => {
	const $ = (sel, from = document) => from.querySelector(sel);
	const $$ = (sel, from = document) => [...from.querySelectorAll(sel)];
	const reducedMotion = window.matchMedia("(prefers-reduced-motion: reduce)");
	const toast = (kind, title, message) => window.sdmToast?.show({ kind, title, message });

	const nowPlaying = document.getElementById("now-playing");
	const select = $("[data-genre-select]");
	const genre = () => select.value;

	// ── Abas ────────────────────────────────────────────────────────────
	// A aba fica no hash (#pedir) para os atalhos do ícone e o botão Voltar
	// do Android. Voltar sempre leva a "Ouvir": só a saída dela empilha uma
	// entrada no histórico, as demais trocas substituem.
	const views = $$("[data-view]");
	const names = views.map((el) => el.dataset.view);
	const HOME = names[0];
	const viewFromHash = () => (names.includes(location.hash.slice(1)) ? location.hash.slice(1) : HOME);
	const chat = $("[data-chat-src]"); // null com o chat desligado no painel
	const scroll = {};
	let current = null;

	// Lado de onde a próxima aba entra (1 = direita, -1 = esquerda); só o
	// gesto de deslizar preenche (ver "Gestos").
	let enterFrom = 0;

	const render = (name) => {
		if (name === current) {
			window.scrollTo({ top: 0, behavior: reducedMotion.matches ? "auto" : "smooth" });
			return;
		}
		if (current) scroll[current] = window.scrollY;
		current = name;
		document.body.dataset.currentView = name;
		views.forEach((el) => {
			el.hidden = el.dataset.view !== name;
		});
		if (chat) showChat(name === "chat");
		$$("[data-tab]").forEach((el) => {
			if (el.dataset.tab === name) el.setAttribute("aria-current", "page");
			else el.removeAttribute("aria-current");
		});
		window.scrollTo(0, scroll[name] || 0);
		if (enterFrom && !reducedMotion.matches) {
			views
				.find((el) => el.dataset.view === name)
				.animate([{ opacity: 0.3, transform: `translateX(${enterFrom * 35}%)` }, { opacity: 1, transform: "none" }], { duration: 220, easing: "ease-out" });
		}
		enterFrom = 0;
		if (name === "pedir") loadRequests();
	};

	const go = (name) => {
		if (name === viewFromHash()) {
			render(name);
			return;
		}
		// Com o chat carregado, back() poderia voltar uma página dentro do
		// iframe (ele divide o histórico com o app) em vez de trocar a aba.
		if (name === HOME && history.state?.appTab && !chat?.src) {
			history.back();
			return;
		}
		const url = name === HOME ? location.pathname : `#${name}`;
		if (viewFromHash() === HOME && !history.state?.appTab) history.pushState({ appTab: true }, "", url);
		else history.replaceState(history.state, "", url);
		render(name);
	};
	document.addEventListener("click", (event) => {
		const tab = event.target.closest("[data-tab]");
		if (!tab) return;
		event.preventDefault();
		go(tab.dataset.tab);
	});
	window.addEventListener("popstate", () => {
		if (viewFromHash() !== current) render(viewFromHash());
	});

	// O painel de pedidos precisa do token CSRF e da fila atual: carrega ao
	// abrir a aba e recarrega nas próximas vezes, menos com busca em curso.
	const requests = $("[data-requests]");
	const loadRequests = () => {
		if ($('input[type="search"]', requests)?.value.trim()) return;
		return htmx
			.ajax("GET", "/pedidos/modal", { target: requests, swap: "innerHTML" })
			.catch(() => {})
			.then(() => {
				const loaded = !!$("[data-panel]", requests);
				$("[data-requests-error]").hidden = loaded;
				requests.hidden = !loaded;
			});
	};
	$("[data-requests-retry]").addEventListener("click", loadRequests);

	// ── Chat ────────────────────────────────────────────────────────────
	// Carrega na primeira visita e continua conectado nas outras abas: em vez
	// de hidden (que zera o tamanho do iframe e perde a rolagem da conversa),
	// a seção fica inert e invisível (ver .app-chat[inert]).
	const showChat = (open) => {
		const section = chat.closest("[data-view]");
		if (open && !chat.src) {
			chat.addEventListener("load", () => {
				$("[data-chat-loading]").hidden = true;
				chat.dataset.ready = "";
			}, { once: true });
			chat.src = chat.dataset.chatSrc;
		}
		section.hidden = !chat.src;
		section.inert = !open;
		fitKeyboard();
	};

	// O teclado cobre a página sem redimensioná-la; só o visualViewport encolhe,
	// inclusive com o foco dentro do iframe. Enquanto se digita, o chat ocupa
	// exatamente a área visível, sem topo nem abas.
	const viewport = window.visualViewport;
	const fitKeyboard = () => {
		if (!viewport) return;
		const typing = current === "chat" && viewport.scale < 1.05 && document.documentElement.clientHeight - viewport.height > 120;
		document.body.classList.toggle("app-typing", typing);
		if (!typing) return;
		document.body.style.setProperty("--app-visible-top", `${viewport.offsetTop}px`);
		document.body.style.setProperty("--app-visible-height", `${viewport.height}px`);
	};
	if (chat && viewport) {
		viewport.addEventListener("resize", fitKeyboard);
		viewport.addEventListener("scroll", fitKeyboard);
	}

	// ── Programação ─────────────────────────────────────────────────────
	document.addEventListener("click", (event) => {
		const seg = event.target.closest("[data-segment]");
		if (!seg) return;
		document.body.dataset.currentList = seg.dataset.segment;
		$$("[data-segment]").forEach((el) => el.setAttribute("aria-pressed", String(el === seg)));
	});

	// ── Tocando agora ───────────────────────────────────────────────────
	const artBox = $("[data-art]");
	let shown = "";

	const swapArt = (src) => {
		const img = new Image();
		img.alt = "";
		img.decoding = "async";
		const place = () => {
			if (artBox.dataset.src !== src) return; // já trocou de novo
			const old = $$("img", artBox);
			artBox.append(img);
			if (!reducedMotion.matches) img.animate([{ opacity: 0, transform: "scale(1.04)" }, { opacity: 1, transform: "none" }], { duration: 450, easing: "ease-out" });
			setTimeout(() => old.forEach((el) => el.remove()), reducedMotion.matches ? 0 : 450);
			$$("[data-art-copy]").forEach((el) => {
				el.src = src;
			});
		};
		artBox.dataset.src = src;
		img.onload = place;
		img.onerror = () => {
			if (src !== stationPhoto()) swapArt(stationPhoto());
		};
		img.src = src;
	};
	const stationPhoto = () => $(`[data-station="${genre()}"] img`)?.getAttribute("src") || "";

	const syncNow = () => {
		const title = $("[data-now-title]", nowPlaying)?.textContent.trim() || "";
		const artist = $("[data-now-artist]", nowPlaying)?.textContent.trim() || "";
		const cover = $("img", nowPlaying)?.getAttribute("src") || "";
		const id = $("[data-song-cover]", nowPlaying)?.dataset.songId || "0";
		const key = [id, title, artist, cover, genre()].join("\n");
		if (key === shown) return;
		shown = key;
		$$("[data-app-title]").forEach((el) => (el.textContent = title));
		$$("[data-app-artist]").forEach((el) => (el.textContent = artist));
		// Sem capa própria o servidor manda o logotipo; a foto da rádio fica
		// melhor em tela cheia.
		const src = !cover || cover.includes("/logotipo.svg") ? stationPhoto() : cover;
		if (artBox.dataset.src !== src) swapArt(src);
		loadVotes(id);
	};

	// ── Votos ───────────────────────────────────────────────────────────
	const voteBtns = $$("[data-app-vote]");
	let songID = "0";
	let voting = false;

	const showVotes = (data) => {
		voteBtns.forEach((btn) => {
			const like = btn.dataset.appVote === "1";
			btn.disabled = songID === "0";
			btn.setAttribute("aria-pressed", String(!!data && data.userVote === Number(btn.dataset.appVote)));
			$("[data-app-vote-count]", btn).textContent = data ? String(like ? data.likes : data.dislikes) : "";
		});
	};
	const votesURL = (id) => `/api/songs/${encodeURIComponent(id)}/votes`;

	const loadVotes = (id) => {
		if (id === songID) return;
		songID = id;
		showVotes(null);
		if (id === "0") return;
		fetch(votesURL(id))
			.then((res) => (res.ok ? res.json() : null))
			.then((data) => data && songID === id && showVotes(data))
			.catch(() => {});
	};

	voteBtns.forEach((btn) =>
		btn.addEventListener("click", async () => {
			if (voting) return;
			voting = true;
			const id = songID;
			const csrf = /(?:^|; )sdm_csrf=([^;]*)/.exec(document.cookie)?.[1] || "";
			try {
				const res = await fetch(`${votesURL(id)}?vote=${btn.dataset.appVote}`, {
					method: "POST",
					headers: { "X-CSRF-Token": decodeURIComponent(csrf) },
				});
				if (!res.ok) throw new Error(String(res.status));
				const data = await res.json();
				if (songID === id) showVotes(data);
			} catch (err) {
				toast("error", "Voto não registrado", err.message === "429" ? "Muitos votos em pouco tempo. Tente em instantes." : "Confira sua conexão e tente de novo.");
			} finally {
				voting = false;
			}
		}),
	);

	// ── Rádios ──────────────────────────────────────────────────────────
	// Mudar o <select> e disparar "change" aciona player.js (troca o áudio),
	// listeners.js e o hx-get que recarrega as listas da Programação.
	const syncStation = () => {
		const label = select.selectedOptions[0].textContent.trim();
		$$("[data-app-station]").forEach((el) => (el.textContent = label));
		$$("[data-station]").forEach((el) => {
			el.setAttribute("aria-pressed", String(el.dataset.station === genre()));
		});
	};

	$$("[data-station]").forEach((btn) =>
		btn.addEventListener("click", () => {
			if (btn.dataset.station === genre()) {
				const player = $("[data-player]");
				if (player.dataset.state !== "playing" && player.dataset.state !== "loading") $("[data-player-toggle]").click();
				return;
			}
			select.value = btn.dataset.station;
			// biome-ignore lint/suspicious/noDocumentCookie: cookieStore não existe no Safari antigo
			document.cookie = `sdm_app_genre=${genre()}; path=/app; max-age=31536000; samesite=lax`;
			select.dispatchEvent(new Event("change", { bubbles: true }));
			syncStation();
		}),
	);

	$("[data-mini-toggle]").addEventListener("click", () => $("[data-player-toggle]").click());

	// ── Compartilhar ────────────────────────────────────────────────────
	// Mesma URL do popover do site (ver shareURL em share.js): ?musica= faz a
	// prévia do link mostrar a faixa.
	const share = async (data) => {
		try {
			if (navigator.share) await navigator.share(data);
			else {
				await navigator.clipboard.writeText(`${data.text}\n${data.url}`);
				toast("success", "Link copiado!", "Agora é só colar na conversa.");
			}
		} catch (err) {
			if (err.name !== "AbortError") toast("error", "Não deu para compartilhar", "Tente de novo em instantes.");
		}
	};
	$("[data-app-share]").addEventListener("click", () => {
		const url = new URL("/", location.origin);
		if (genre() !== "geral") url.searchParams.set("genre", genre());
		if (songID !== "0") url.searchParams.set("musica", songID);
		const title = $("[data-app-title]").textContent;
		const artist = $("[data-app-artist]").textContent;
		share({ text: `\u{1F333}\u{1F3B6} ${title} – ${artist} está tocando agora na ${$("[data-player]").dataset.radioName}`, url: url.toString() });
	});
	$("[data-app-share-app]").addEventListener("click", () => share({ text: "\u{1F333}\u{1F3B6} Ouça a Rádio Som do Mato no celular", url: `${location.origin}/app` }));

	// ── Gestos ──────────────────────────────────────────────────────────
	// Deslizar para os lados troca de aba, na ordem da barra de baixo; puxar
	// para baixo no topo da página atualiza os dados. Nada recarrega a página:
	// isso cortaria o áudio. Os toques dentro do iframe do chat não chegam
	// aqui; naquela aba, o gesto vale no topo e na barra de baixo.
	const pull = $("[data-pull]");
	const tabs = $$(".app-tabs [data-tab]").map((el) => el.dataset.tab);
	const EDGE = 24; // a borda da tela é do "voltar" do sistema
	const PULL_AT = 64;
	let drag = null;
	let refreshing = false;

	const showPull = (distance) => {
		pull.style.setProperty("--pull", `${distance}px`);
		pull.style.setProperty("--pull-progress", String(Math.min(distance / PULL_AT, 1)));
	};

	const refresh = async () => {
		refreshing = true;
		pull.classList.add("is-refreshing");
		showPull(PULL_AT);
		const jobs = [window.sdmRefreshNowPlaying()];
		if (current === "programacao") {
			jobs.push(htmx.ajax("GET", "/app/programacao", { source: select, target: "#app-schedule", swap: "innerHTML" }));
		}
		if (current === "pedir") {
			const search = $('input[type="search"]', requests);
			if (search?.value.trim()) htmx.trigger(search.form, "search");
			else jobs.push(loadRequests());
		}
		const id = songID;
		if (id !== "0") {
			jobs.push(
				fetch(votesURL(id))
					.then((res) => (res.ok ? res.json() : null))
					.then((data) => data && songID === id && !voting && showVotes(data)),
			);
		}
		// O mínimo evita que o indicador só pisque numa conexão rápida.
		const [[first]] = await Promise.all([Promise.allSettled(jobs), new Promise((done) => setTimeout(done, 500))]);
		if (first.value !== true) toast("error", "Não deu para atualizar", "Confira sua conexão e tente de novo.");
		refreshing = false;
		pull.classList.remove("is-refreshing");
		showPull(0);
	};

	const endDrag = (event) => {
		const done = drag;
		drag = null;
		if (!done?.axis) return;
		const cancelled = event.type !== "touchend";
		if (done.axis === "y") {
			pull.classList.remove("is-dragging");
			if (!cancelled && done.distance >= PULL_AT) refresh();
			else showPull(0);
			return;
		}
		const from = done.view.style.transform;
		done.view.style.transform = "";
		// Um toque rápido basta; devagar, é preciso arrastar mais.
		const fast = Math.abs(done.dx) / (event.timeStamp - done.time) > 0.4;
		if (!cancelled && done.target && Math.abs(done.dx) > (fast ? 40 : window.innerWidth * 0.3)) {
			enterFrom = done.dx < 0 ? 1 : -1;
			go(done.target);
		} else if (!reducedMotion.matches) {
			done.view.animate([{ transform: from }, { transform: "none" }], { duration: 180, easing: "ease-out" });
		}
	};

	document.body.addEventListener(
		"touchstart",
		(event) => {
			if (event.touches.length > 1) {
				// Segundo dedo é zoom: desfaz o arrasto em curso.
				endDrag({ type: "touchcancel" });
				return;
			}
			drag = null;
			const { clientX: x, clientY: y } = event.touches[0];
			if (x < EDGE || x > window.innerWidth - EDGE || window.visualViewport?.scale > 1.05) return;
			if (event.target.closest("input, textarea, select, dialog, .sdm-toasts")) return;
			drag = { x, y, dx: 0, time: event.timeStamp, top: window.scrollY <= 0, axis: null };
		},
		{ passive: true },
	);

	document.body.addEventListener(
		"touchmove",
		(event) => {
			if (!drag) return;
			const dx = event.touches[0].clientX - drag.x;
			const dy = event.touches[0].clientY - drag.y;
			if (!drag.axis) {
				if (Math.hypot(dx, dy) < 8) return;
				if (Math.abs(dx) > Math.abs(dy) * 1.2 && tabs.includes(current)) {
					drag.axis = "x";
					drag.view = views.find((el) => el.dataset.view === current);
				} else if (dy > Math.abs(dx) && drag.top && !refreshing && current !== "chat") {
					drag.axis = "y";
					pull.classList.add("is-dragging");
				} else {
					drag = null; // rolagem comum
					return;
				}
			}
			if (event.cancelable) event.preventDefault();
			if (drag.axis === "y") {
				drag.distance = Math.min(Math.max(dy, 0) * 0.5, PULL_AT * 1.4);
				showPull(drag.distance);
				return;
			}
			drag.dx = dx;
			drag.target = tabs[tabs.indexOf(current) + (dx < 0 ? 1 : -1)];
			// Na primeira e na última aba o arrasto resiste: não há vizinha.
			if (!reducedMotion.matches) drag.view.style.transform = `translateX(${dx * (drag.target ? 0.6 : 0.15)}px)`;
		},
		{ passive: false },
	);
	document.body.addEventListener("touchend", endDrag);
	document.body.addEventListener("touchcancel", endDrag);

	// ── Início ──────────────────────────────────────────────────────────
	new MutationObserver(syncNow).observe(nowPlaying, { childList: true, subtree: true });
	syncStation();
	syncNow();
	render(viewFromHash());

	if ("serviceWorker" in navigator) {
		navigator.serviceWorker.register("/sw.js", { scope: "/app" }).catch(() => {});
	}
})();
