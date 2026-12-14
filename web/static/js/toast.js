// Avisos (toasts) ao pedir ou enviar uma música.
//
// De onde vêm os avisos:
//  - HX-Trigger "sdmToast" nas respostas de /pedidos/solicitar e
//    /enviar/baixar (ver respondToast em api/internal/httpserver/toast.go);
//  - o fim de um download: quando o aviso de "envio iniciado" traz jobId,
//    este script acompanha /enviar/progresso/<id> por conta própria (mesmo
//    que o modal seja fechado ou a pessoa mude de página via hx-boost) e
//    mostra o aviso embutido no fragmento final (data-sdm-toast);
//  - respostas de erro sem corpo útil para o htmx (ex.: 429 do rate limit),
//    que antes não mostravam nada.
//
// Como aparecem vem da configuração salva em /admin/avisos, embutida em toda
// página em #sdm-toast-config (ver templates/toast_config.go).
//
// Carregado no <head> e uma única vez: o hx-boost troca só o <body>, então o
// contêiner dos avisos é recriado sob demanda quando some.
(function () {
	if (window.sdmToast) return;

	const DEFAULTS = {
		enabled: true,
		position: "bottom-right",
		mobilePosition: "bottom",
		style: "glass",
		duration: 5,
		errorDuration: 8,
		maxVisible: 3,
		showProgress: true,
		pauseOnHover: true,
		showClose: true,
		showCover: true,
		onRequest: true,
		onSend: true,
		onSendDone: true,
	};

	const EVENT_FLAG = { request: "onRequest", send: "onSend", sendDone: "onSendDone" };

	const ICONS = {
		success: '<path d="M20 6 9 17l-5-5"/>',
		error: '<path d="M12 8v5"/><path d="M12 16.5h.01"/><circle cx="12" cy="12" r="9"/>',
		info: '<path d="M12 4v11"/><path d="m7 10 5 5 5-5"/><path d="M5 20h14"/>',
	};

	const reducedMotion = window.matchMedia("(prefers-reduced-motion: reduce)");
	const mobile = window.matchMedia("(max-width: 639px)");

	function readConfig() {
		const el = document.getElementById("sdm-toast-config");
		let saved = {};
		try {
			saved = el ? JSON.parse(el.dataset.config || "{}") : {};
		} catch {}
		return Object.assign({}, DEFAULTS, saved);
	}

	// ── Contêiner ───────────────────────────────────────────────────────
	// popover="manual" põe os avisos na camada de topo, acima de um <dialog>
	// aberto com showModal() (modais de Pedidos/Enviar); reexibir o popover
	// o coloca acima do último modal aberto.
	function region(cfg) {
		let box = document.getElementById("sdm-toasts");
		if (!box || !box.isConnected) {
			box = document.createElement("section");
			box.id = "sdm-toasts";
			box.className = "sdm-toasts";
			box.setAttribute("aria-label", "Avisos");
			box.setAttribute("aria-live", "polite");
			if ("popover" in box) box.popover = "manual";
			document.body.appendChild(box);
		}
		box.dataset.position = cfg.position;
		box.dataset.mobile = cfg.mobilePosition;
		const header = document.getElementById("site-header");
		const headerBottom = header ? Math.max(0, Math.ceil(header.getBoundingClientRect().bottom)) : 0;
		box.style.setProperty("--sdm-toast-header", headerBottom + "px");
		if (box.showPopover) {
			try {
				if (box.matches(":popover-open")) box.hidePopover();
				box.showPopover();
			} catch {}
		}
		return box;
	}

	function isTop(cfg) {
		return mobile.matches ? cfg.mobilePosition === "top" : cfg.position.startsWith("top");
	}

	// Direção de entrada/saída: dos cantos laterais vem de lado; do centro e
	// no celular, de cima/baixo.
	function offset(cfg) {
		if (!mobile.matches) {
			if (cfg.position.endsWith("right")) return "translateX(28px)";
			if (cfg.position.endsWith("left")) return "translateX(-28px)";
		}
		return isTop(cfg) ? "translateY(-18px)" : "translateY(18px)";
	}

	// ── Deduplicação (replay do SSE, abas recarregadas) ─────────────────
	const SEEN_KEY = "sdm-toast-seen";
	function seen(id) {
		if (!id) return false;
		try {
			const list = JSON.parse(sessionStorage.getItem(SEEN_KEY) || "[]");
			if (list.includes(id)) return true;
			list.push(id);
			sessionStorage.setItem(SEEN_KEY, JSON.stringify(list.slice(-50)));
		} catch {}
		return false;
	}

	// ── Um aviso ────────────────────────────────────────────────────────
	const live = new Map(); // jobId -> elemento do aviso "baixando…"

	function icon(kind) {
		return `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">${ICONS[kind] || ICONS.info}</svg>`;
	}

	function fill(el, t, cfg) {
		const kind = ICONS[t.kind] ? t.kind : "info";
		el.dataset.kind = kind;
		el.setAttribute("role", kind === "error" ? "alert" : "status");
		el.classList.toggle("is-pausable", !!cfg.pauseOnHover);
		el.classList.toggle("has-bar", !!cfg.showProgress);
		el.classList.toggle("is-busy", kind === "info" && !!t.jobId);

		const media = el.querySelector(".sdm-toast-media");
		media.replaceChildren();
		if (cfg.showCover && t.cover) {
			const img = document.createElement("img");
			img.src = t.cover;
			img.alt = "";
			img.decoding = "async";
			img.addEventListener("error", () => {
				img.remove();
				media.classList.remove("has-cover");
			});
			media.appendChild(img);
			media.classList.add("has-cover");
		} else {
			media.classList.remove("has-cover");
		}
		const badge = document.createElement("span");
		badge.className = "sdm-toast-icon";
		badge.innerHTML = icon(kind);
		media.appendChild(badge);

		el.querySelector(".sdm-toast-title").textContent = t.title || "";
		const msg = el.querySelector(".sdm-toast-msg");
		msg.textContent = t.message || "";
		msg.hidden = !t.message;

		// Reinicia o cronômetro: a barra (animação CSS) É o cronômetro — o
		// aviso some no animationend, então pausar a animação (hover/toque)
		// pausa o tempo junto.
		const seconds = kind === "error" ? cfg.errorDuration : cfg.duration;
		el.style.setProperty("--sdm-toast-duration", Math.max(1, Number(seconds) || 5) + "s");
		const bar = el.querySelector(".sdm-toast-bar");
		bar.style.animation = "none";
		void bar.offsetWidth;
		bar.style.animation = "";
	}

	function build(t, cfg) {
		const el = document.createElement("div");
		el.className = "sdm-toast";
		el.dataset.style = cfg.style;
		el.innerHTML =
			'<div class="sdm-toast-media"></div>' +
			'<div class="sdm-toast-body"><p class="sdm-toast-title"></p><p class="sdm-toast-msg"></p></div>' +
			(cfg.showClose
				? '<button type="button" class="sdm-toast-close" aria-label="Fechar aviso"><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" aria-hidden="true"><path d="M18 6 6 18M6 6l12 12"/></svg></button>'
				: "") +
			'<span class="sdm-toast-bar" aria-hidden="true"></span>';
		fill(el, t, cfg);

		el.querySelector(".sdm-toast-bar").addEventListener("animationend", () => dismiss(el, cfg));
		el.querySelector(".sdm-toast-close")?.addEventListener("click", () => dismiss(el, cfg));
		swipeToDismiss(el, cfg);
		return el;
	}

	function enter(el, cfg) {
		if (reducedMotion.matches) {
			el.animate([{ opacity: 0 }, { opacity: 1 }], { duration: 150 });
			return;
		}
		el.animate(
			[
				{ opacity: 0, transform: `${offset(cfg)} scale(0.96)` },
				{ opacity: 1, transform: "none" },
			],
			{ duration: 380, easing: "cubic-bezier(0.22, 1, 0.36, 1)" },
		);
	}

	function dismiss(el, cfg, exitTransform) {
		if (el.dataset.leaving) return;
		el.dataset.leaving = "1";
		for (const [id, node] of live) if (node === el) live.delete(id);
		const h = el.offsetHeight;
		const done = () => {
			el.remove();
			const box = document.getElementById("sdm-toasts");
			if (box && !box.children.length) {
				try {
					box.hidePopover?.();
				} catch {}
			}
		};
		if (reducedMotion.matches) {
			el.animate([{ opacity: 1 }, { opacity: 0 }], { duration: 120 }).finished.then(done, done);
			return;
		}
		el.style.pointerEvents = "none";
		el.animate(
			[
				{ opacity: 1, transform: getComputedStyle(el).transform === "none" ? "none" : getComputedStyle(el).transform, height: h + "px" },
				{ opacity: 0, transform: exitTransform || `${offset(cfg)} scale(0.96)`, height: h + "px", offset: 0.6 },
				{ opacity: 0, transform: exitTransform || `${offset(cfg)} scale(0.96)`, height: "0px", marginTop: "calc(var(--sdm-toast-gap) / -2)", marginBottom: "calc(var(--sdm-toast-gap) / -2)", paddingTop: "0px", paddingBottom: "0px" },
			],
			{ duration: 320, easing: "cubic-bezier(0.4, 0, 0.2, 1)", fill: "forwards" },
		).finished.then(done, done);
	}

	// Arrastar para o lado dispensa o aviso (natural no celular). Enquanto o
	// dedo está sobre o aviso, o tempo fica pausado (.is-held).
	function swipeToDismiss(el, cfg) {
		let startX = 0;
		let dx = 0;
		let dragging = false;
		el.addEventListener("pointerdown", (e) => {
			if (e.target.closest(".sdm-toast-close") || e.button !== 0) return;
			dragging = true;
			startX = e.clientX;
			dx = 0;
			el.classList.add("is-held");
			el.setPointerCapture?.(e.pointerId);
		});
		el.addEventListener("pointermove", (e) => {
			if (!dragging) return;
			dx = e.clientX - startX;
			if (Math.abs(dx) < 4) return;
			el.style.transition = "none";
			el.style.transform = `translateX(${dx}px)`;
			el.style.opacity = String(Math.max(0.2, 1 - Math.abs(dx) / 260));
		});
		const end = () => {
			if (!dragging) return;
			dragging = false;
			el.classList.remove("is-held");
			if (Math.abs(dx) > Math.min(110, el.offsetWidth * 0.3)) {
				dismiss(el, cfg, `translateX(${dx > 0 ? 110 : -110}%)`);
				return;
			}
			el.style.transition = "transform 200ms ease, opacity 200ms ease";
			el.style.transform = "";
			el.style.opacity = "";
		};
		el.addEventListener("pointerup", end);
		el.addEventListener("pointercancel", end);
	}

	// show exibe um aviso. opts.cfg substitui a configuração salva (prévia do
	// painel) e opts.force ignora os interruptores de evento.
	function show(t, opts = {}) {
		if (!t || (!t.title && !t.message)) return null;
		const cfg = opts.cfg || readConfig();
		if (!opts.force) {
			if (!cfg.enabled) return null;
			const flag = EVENT_FLAG[t.event];
			if (flag && cfg[flag] === false) return null;
		}
		if (seen(t.id)) return null;

		const box = region(cfg);

		// Fim de um download cujo aviso "baixando…" ainda está na tela: o
		// mesmo aviso vira o de sucesso/erro, em vez de empilhar outro.
		const sourceJob = t.id && t.id.startsWith("job-") ? t.id.slice(4) : "";
		const current = sourceJob && live.get(sourceJob);
		if (current && current.isConnected && !current.dataset.leaving) {
			live.delete(sourceJob);
			fill(current, t, cfg);
			current.animate([{ transform: "scale(0.98)" }, { transform: "none" }], { duration: 260, easing: "ease-out" });
			return current;
		}

		const el = build(t, cfg);
		if (isTop(cfg)) box.prepend(el);
		else box.append(el);
		if (t.jobId) live.set(t.jobId, el);
		enter(el, cfg);

		const visible = [...box.children].filter((c) => !c.dataset.leaving);
		const extra = visible.length - (Number(cfg.maxVisible) || 3);
		if (extra > 0) {
			const oldest = isTop(cfg) ? visible.slice(-extra) : visible.slice(0, extra);
			oldest.forEach((o) => dismiss(o, cfg));
		}
		return el;
	}

	// ── Acompanhamento do download ──────────────────────────────────────
	const JOBS_KEY = "sdm-toast-jobs";
	const watching = new Set();

	function storedJobs() {
		try {
			return JSON.parse(sessionStorage.getItem(JOBS_KEY) || "[]");
		} catch {
			return [];
		}
	}
	function storeJobs(list) {
		try {
			sessionStorage.setItem(JOBS_KEY, JSON.stringify(list));
		} catch {}
	}
	function forgetJob(id) {
		watching.delete(id);
		storeJobs(storedJobs().filter((j) => j.id !== id));
	}

	function watchJob(id) {
		if (!id || watching.has(id) || !window.EventSource) return;
		watching.add(id);
		if (!storedJobs().some((j) => j.id === id)) storeJobs([...storedJobs(), { id, at: Date.now() }]);

		const es = new EventSource("/enviar/progresso/" + encodeURIComponent(id));
		let errors = 0;
		es.addEventListener("progress", (e) => {
			if (!e.data.includes("data-sdm-toast")) return;
			const doc = new DOMParser().parseFromString(e.data, "text/html");
			const marker = doc.querySelector("[data-sdm-toast]");
			if (!marker) return;
			es.close();
			forgetJob(id);
			try {
				show(JSON.parse(marker.getAttribute("data-sdm-toast")));
			} catch {}
		});
		es.addEventListener("error", () => {
			// Job inexistente (404, já expirado) fecha o EventSource; quedas
			// passageiras reconectam sozinhas, com um limite.
			if (es.readyState === EventSource.CLOSED || ++errors > 6) {
				es.close();
				forgetJob(id);
			}
		});
	}

	// Downloads em andamento antes de um recarregamento da página.
	function resumeJobs() {
		const fresh = storedJobs().filter((j) => Date.now() - j.at < 10 * 60 * 1000);
		storeJobs(fresh);
		fresh.forEach((j) => watchJob(j.id));
	}

	// ── Integração com o htmx ───────────────────────────────────────────
	document.addEventListener("sdmToast", (evt) => {
		const d = evt.detail || {};
		const t = { kind: d.kind, event: d.event, title: d.title, message: d.message, cover: d.cover, jobId: d.jobId, id: d.id };
		const el = show(t);
		if (t.jobId) watchJob(t.jobId);
		if (!el && t.jobId) live.delete(t.jobId);
	});

	// Ações que o htmx não consegue mostrar: respostas de erro (ex.: 429 do
	// limite de pedidos por IP) e falhas de rede.
	const ACTIONS = [
		{ path: "/pedidos/solicitar", event: "request", title: "Não deu para pedir agora" },
		{ path: "/enviar/baixar", event: "send", title: "Envio não iniciado" },
	];
	function actionFor(evt) {
		const path = evt.detail?.pathInfo?.requestPath || evt.detail?.requestConfig?.path || "";
		return ACTIONS.find((a) => path.startsWith(a.path));
	}
	document.addEventListener("htmx:responseError", (evt) => {
		const action = actionFor(evt);
		if (!action) return;
		const xhr = evt.detail.xhr;
		let text = (xhr?.responseText || "").trim();
		if (!text || text.length > 160 || text.startsWith("<")) text = "Tente de novo em instantes.";
		show({ kind: "error", event: action.event, title: action.title, message: text });
	});
	document.addEventListener("htmx:sendError", (evt) => {
		const action = actionFor(evt);
		if (!action) return;
		show({ kind: "error", event: action.event, title: "Sem conexão", message: "Confira sua internet e tente de novo." });
	});

	// ── Prévia no painel (/admin/avisos) ────────────────────────────────
	function configFromForm(form) {
		const val = (n) => form.elements[n]?.value;
		const on = (n) => !!form.elements[n]?.checked;
		const radio = (n) => form.querySelector(`input[name="${n}"]:checked`)?.value;
		return Object.assign({}, DEFAULTS, {
			enabled: true,
			position: radio("position") || DEFAULTS.position,
			mobilePosition: radio("mobile_position") || DEFAULTS.mobilePosition,
			style: radio("style") || DEFAULTS.style,
			duration: Number(val("duration_seconds")) || DEFAULTS.duration,
			errorDuration: Number(val("error_duration_seconds")) || DEFAULTS.errorDuration,
			maxVisible: Number(val("max_visible")) || DEFAULTS.maxVisible,
			showProgress: on("show_progress"),
			pauseOnHover: on("pause_on_hover"),
			showClose: on("show_close"),
			showCover: on("show_cover"),
		});
	}

	const SAMPLES = {
		success: { kind: "success", title: "Pedido adicionado à fila!", message: "Evidências — Chitãozinho & Xororó" },
		info: { kind: "info", title: "Baixando sua música…", message: "Ainda Ontem Chorei de Saudade — João Mineiro & Marciano" },
		error: { kind: "error", title: "Pedido não aceito", message: "Essa música tocou há pouco. Tente de novo mais tarde." },
	};
	document.addEventListener("click", (evt) => {
		const btn = evt.target.closest("[data-toast-preview]");
		if (!btn) return;
		const form = btn.closest("form[data-toast-form]");
		if (!form) return;
		const sample = Object.assign({}, SAMPLES[btn.dataset.toastPreview] || SAMPLES.success);
		sample.cover = document.querySelector("[data-song-cover] img")?.getAttribute("src") || "/static/images/logotipo.svg";
		show(sample, { cfg: configFromForm(form), force: true });
	});

	window.sdmToast = { show, watchJob };

	if (document.readyState === "loading") document.addEventListener("DOMContentLoaded", resumeJobs, { once: true });
	else resumeJobs();
})();
