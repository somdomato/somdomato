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
	const scroll = {};
	let current = null;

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
		$$("[data-tab]").forEach((el) => {
			if (el.dataset.tab === name) el.setAttribute("aria-current", "page");
			else el.removeAttribute("aria-current");
		});
		window.scrollTo(0, scroll[name] || 0);
		if (name === "pedir") loadRequests();
	};

	document.addEventListener("click", (event) => {
		const tab = event.target.closest("[data-tab]");
		if (!tab) return;
		event.preventDefault();
		const name = tab.dataset.tab;
		if (name === viewFromHash()) {
			render(name);
			return;
		}
		if (name === HOME && history.state?.appTab) {
			history.back();
			return;
		}
		const url = name === HOME ? location.pathname : `#${name}`;
		if (viewFromHash() === HOME) history.pushState({ appTab: true }, "", url);
		else history.replaceState(history.state, "", url);
		render(name);
	});
	window.addEventListener("popstate", () => {
		if (viewFromHash() !== current) render(viewFromHash());
	});

	// O painel de pedidos precisa do token CSRF e da fila atual: carrega ao
	// abrir a aba e recarrega nas próximas vezes, menos com busca em curso.
	const requests = $("[data-requests]");
	const loadRequests = () => {
		if ($('input[type="search"]', requests)?.value.trim()) return;
		htmx
			.ajax("GET", "/pedidos/modal", { target: requests, swap: "innerHTML" })
			.catch(() => {})
			.then(() => {
				const loaded = !!$("[data-panel]", requests);
				$("[data-requests-error]").hidden = loaded;
				requests.hidden = !loaded;
			});
	};
	$("[data-requests-retry]").addEventListener("click", loadRequests);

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
	const syncStation = ({ smooth = false } = {}) => {
		const label = select.selectedOptions[0].textContent.trim();
		$$("[data-app-station]").forEach((el) => (el.textContent = label));
		$$("[data-station]").forEach((el) => {
			const on = el.dataset.station === genre();
			el.setAttribute("aria-pressed", String(on));
			if (!on) return;
			// scrollIntoView rolaria a página junto; aqui só o carrossel anda.
			const rail = el.parentElement;
			rail.scrollTo({ left: el.offsetLeft - (rail.clientWidth - el.offsetWidth) / 2, behavior: smooth && !reducedMotion.matches ? "smooth" : "auto" });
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
			syncStation({ smooth: true });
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

	// ── Início ──────────────────────────────────────────────────────────
	new MutationObserver(syncNow).observe(nowPlaying, { childList: true, subtree: true });
	syncStation();
	syncNow();
	render(viewFromHash());

	if ("serviceWorker" in navigator) {
		navigator.serviceWorker.register("/sw.js", { scope: "/app" }).catch(() => {});
	}
})();
