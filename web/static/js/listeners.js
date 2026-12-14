// Indicador de ouvintes do player (components.ListenersBadge em
// player.templ): ouvintes agora e pico da rádio selecionada, e um painel
// com todas as rádios e o total. O estado inicial vem renderizado do
// servidor em data-listeners-state; depois o evento SSE "listeners-update"
// (a cada 10s, ver internal/listeners) traz o estado novo, e a troca de
// rádio só re-renderiza o que já temos — os números de todas as rádios
// chegam juntos em cada evento.
//
// Reexecutado quando o #player-bar é recriado (entrar/sair do /admin): o
// estado é relido do DOM a cada execução, mas os listeners globais são
// instalados uma única vez.
(() => {
	const fmt = (n) => Number(n || 0).toLocaleString("pt-BR");

	function readInitialState() {
		const root = document.querySelector("[data-listeners]");
		if (!root) return null;
		try {
			return JSON.parse(root.dataset.listenersState || "null");
		} catch {
			return null;
		}
	}

	function currentGenre() {
		return (
			document.getElementById("now-playing")?.dataset.genre ||
			document.querySelector("[data-genre-select]")?.value ||
			""
		);
	}

	// Troca o texto e dá um leve "pulo" no número quando ele muda.
	function setNum(el, value) {
		const text = fmt(value);
		if (el.textContent === text) return;
		const first = el.textContent === "" || el.textContent === "–";
		el.textContent = text;
		if (first) return;
		el.classList.remove("listeners-bump");
		void el.offsetWidth; // reinicia a animação
		el.classList.add("listeners-bump");
	}

	function render() {
		const state = window.sdmListenersState;
		const root = document.querySelector("[data-listeners]");
		if (!state || !root) return;

		const genres = state.genres || {};
		const genre = currentGenre();
		const cur = genres[genre] || { now: 0, peak: 0 };

		root.querySelectorAll("[data-listeners-now]").forEach((el) => setNum(el, cur.now));
		root.querySelectorAll("[data-listeners-peak]").forEach((el) => setNum(el, cur.peak));
		root.querySelectorAll("[data-listeners-total]").forEach((el) => setNum(el, state.total));
		root.querySelectorAll("[data-listeners-total-peak]").forEach((el) => setNum(el, state.totalPeak));

		const trigger = root.querySelector("[data-listeners-trigger]");
		if (trigger) {
			const plural = cur.now === 1 ? "pessoa ouvindo" : "pessoas ouvindo";
			trigger.setAttribute(
				"aria-label",
				`${fmt(cur.now)} ${plural} agora, pico de ${fmt(cur.peak)}. Ver ouvintes de todas as rádios`,
			);
		}

		const top = Math.max(0, ...Object.values(genres).map((g) => g.now || 0));
		root.querySelectorAll("[data-listeners-row]").forEach((row) => {
			const g = genres[row.dataset.listenersRow] || { now: 0, peak: 0 };
			const isCurrent = row.dataset.listenersRow === genre;
			row.setAttribute("aria-current", isCurrent ? "true" : "false");
			row.querySelector("[data-listeners-row-current]")?.classList.toggle("hidden", !isCurrent);
			const now = row.querySelector("[data-listeners-row-now]");
			const peak = row.querySelector("[data-listeners-row-peak]");
			if (now) setNum(now, g.now);
			if (peak) setNum(peak, g.peak);
			const bar = row.querySelector("[data-listeners-row-bar]");
			if (bar) bar.style.width = top > 0 ? `${Math.round(((g.now || 0) * 100) / top)}%` : "0%";
		});

		// Contagem ao lado de cada rádio no menu do seletor (GenreSwitcher).
		document.querySelectorAll("[data-listeners-option-now]").forEach((el) => {
			setNum(el, (genres[el.dataset.listenersOptionNow] || {}).now || 0);
		});
	}

	const initial = readInitialState();
	if (initial) window.sdmListenersState = initial;
	render();

	if (window.sdmListenersInstalled) return;
	window.sdmListenersInstalled = true;

	document.addEventListener("htmx:sseBeforeMessage", (event) => {
		if (event.detail.type !== "listeners-update") return;
		// O payload é JSON: nada de swap no DOM, só atualiza o estado.
		event.preventDefault();
		try {
			window.sdmListenersState = JSON.parse(event.detail.data);
		} catch {
			return;
		}
		render();
	});

	document.addEventListener("change", (event) => {
		if (event.target.closest("[data-genre-select]")) render();
	});
})();
