// Barra de carregamento verde no topo da página (estilo YouTube), em todas
// as páginas — públicas e /admin. Algumas telas demoram a responder (ex.:
// estatísticas) e, sem retorno visual, parecia que o site tinha travado.
//
// Cobre três caminhos:
// - navegação htmx (hx-boost, troca de rádio, filtros e formulários do
//   painel): requisições disparadas por click/submit/change;
// - navegação comum (link ou formulário sem htmx): a barra começa no clique
//   e fica correndo até o navegador trocar de página;
// - volta pelo histórico (bfcache): a barra é zerada.
//
// Requisições de fundo (polling "every", "load", "intersect", busca
// enquanto digita) não acionam a barra, para ela não piscar sozinha.
// Carregado no <head>, antes do htmx; os listeners são instalados uma vez.
(() => {
	if (window.sdmPageLoader) return;

	const TRIGGERS = new Set(["click", "submit", "change"]);
	let bar = null;
	let active = 0;
	let progress = 0;
	let trickleTimer = null;
	let hideTimer = null;

	function ensureBar() {
		// A barra mora em <html>, não em <body>: checar body.contains() aqui
		// criava uma barra nova a cada chamada e nenhuma chegava a aparecer.
		if (bar?.isConnected) return bar;
		bar = document.createElement("div");
		bar.className = "page-loader";
		bar.setAttribute("role", "progressbar");
		bar.setAttribute("aria-label", "Carregando página");
		bar.setAttribute("aria-hidden", "true");
		bar.innerHTML = '<div class="page-loader-bar"><div class="page-loader-glow"></div></div>';
		// Fora do <body> (filho de <html>): o hx-boost troca o <body> inteiro
		// e levaria a barra junto no meio do carregamento.
		document.documentElement.appendChild(bar);
		return bar;
	}

	function setProgress(p) {
		progress = p;
		ensureBar().firstElementChild.style.transform = `scaleX(${p})`;
	}

	function start() {
		active++;
		if (active > 1) return;
		clearTimeout(hideTimer);
		const el = ensureBar();
		el.classList.remove("is-done");
		el.classList.add("is-active");
		// Recomeça do zero sem animar a volta.
		el.firstElementChild.style.transition = "none";
		setProgress(0);
		void el.offsetWidth;
		el.firstElementChild.style.transition = "";
		setProgress(0.12);
		clearInterval(trickleTimer);
		// Avança cada vez mais devagar, sem nunca chegar ao fim sozinha.
		trickleTimer = setInterval(() => {
			if (progress < 0.9) setProgress(progress + (0.9 - progress) * 0.08);
		}, 250);
	}

	function done() {
		if (active === 0) return;
		active--;
		if (active > 0) return;
		clearInterval(trickleTimer);
		const el = ensureBar();
		setProgress(1);
		el.classList.add("is-done");
		hideTimer = setTimeout(() => {
			el.classList.remove("is-active", "is-done");
			el.firstElementChild.style.transition = "none";
			setProgress(0);
		}, 450);
	}

	function reset() {
		active = 0;
		clearInterval(trickleTimer);
		clearTimeout(hideTimer);
		if (bar) bar.classList.remove("is-active", "is-done");
	}

	window.sdmPageLoader = { start, done, reset };

	// ── htmx ──────────────────────────────────────────────────────────
	const tracked = new WeakSet();

	document.addEventListener("htmx:beforeRequest", (event) => {
		const d = event.detail || {};
		const type = d.requestConfig?.triggeringEvent?.type;
		if (!d.boosted && !TRIGGERS.has(type)) return;
		if (d.elt?.closest?.("[data-no-page-loader]")) return;
		if (d.xhr) tracked.add(d.xhr);
		start();
	});

	// afterRequest dispara em sucesso e erro; sendError/timeout cobrem a
	// falha de rede. O WeakSet garante um único done() por requisição.
	const finish = (event) => {
		const xhr = event.detail?.xhr;
		if (!xhr || !tracked.has(xhr)) return;
		tracked.delete(xhr);
		done();
	};
	document.addEventListener("htmx:afterRequest", finish);
	document.addEventListener("htmx:sendError", finish);
	document.addEventListener("htmx:timeout", finish);
	document.addEventListener("htmx:sendAbort", finish);

	// ── Navegação comum ───────────────────────────────────────────────
	// Em window e na fase de bolha: roda depois do htmx, que chama
	// preventDefault() nos links/formulários que ele mesmo trata.
	window.addEventListener("click", (event) => {
		if (event.defaultPrevented || event.button !== 0) return;
		if (event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
		const a = event.target.closest?.("a[href]");
		if (!a || a.hasAttribute("download") || a.dataset.noPageLoader !== undefined) return;
		if (a.target && a.target !== "_self") return;
		const url = new URL(a.href, location.href);
		if (url.origin !== location.origin) return;
		if (!/^https?:$/.test(url.protocol)) return;
		// Só a âncora mudou: o navegador não carrega nada.
		if (url.pathname === location.pathname && url.search === location.search && url.hash) return;
		// Arquivos (áudio, imagens, exportações) não trocam de página.
		// (ex.: /admin/estatisticas.csv baixa e a página continua a mesma).
		if (/\.[a-z0-9]{2,5}$/i.test(url.pathname)) return;
		if (/^\/(static|music|covers|banners)\//.test(url.pathname)) return;
		start();
	});

	window.addEventListener("submit", (event) => {
		if (event.defaultPrevented) return;
		const form = event.target;
		if (form.method === "dialog" || form.target === "_blank") return;
		if (form.dataset.noPageLoader !== undefined) return;
		start();
	});

	// Voltar/avançar com a página restaurada do bfcache: zera a barra que
	// ficou congelada no meio.
	window.addEventListener("pageshow", (event) => {
		if (event.persisted) reset();
	});
})();
