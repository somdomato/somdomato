// Interatividade de /admin/estatisticas (ver pages/admin/stats.templ e
// charts.go): guia vertical + tooltip com os números ao pairar/tocar nos
// gráficos de linha, tooltip genérico para qualquer [data-tip] (mapa de
// calor, barras, cards) e URL canônica quando os filtros vêm do cookie.
// Tudo por delegação no document, então sobrevive às trocas do htmx.
(() => {
	// Reexecutado a cada navegação via hx-boost: os listeners são globais,
	// basta registrar uma vez.
	if (window.sdmStatsInit) {
		syncCanonicalURL();
		window.sdmStatsConnect();
		return;
	}
	window.sdmStatsInit = true;

	const SVG_NS = "http://www.w3.org/2000/svg";

	const fmt = (v, decimals = 0) =>
		Number(v).toLocaleString("pt-BR", { minimumFractionDigits: decimals, maximumFractionDigits: decimals });

	function el(tag, style, text) {
		const node = document.createElement(tag);
		if (style) node.style.cssText = style;
		if (text !== undefined) node.textContent = text;
		return node;
	}

	// --- URL canônica --------------------------------------------------------

	// Ao abrir /admin/estatisticas "pelado", o servidor restaura os filtros do
	// cookie; a barra de endereço passa a mostrar o estado real (dá para
	// copiar/compartilhar o link).
	function syncCanonicalURL() {
		const content = document.getElementById("stats-content");
		const url = content && content.dataset.url;
		if (url && location.pathname + location.search !== url) {
			history.replaceState(history.state, "", url);
		}
	}
	syncCanonicalURL();

	// --- Tooltip genérico ([data-tip]) ---------------------------------------

	let floatTip = null;
	function getFloatTip() {
		if (!floatTip || !document.body.contains(floatTip)) {
			floatTip = el(
				"div",
				"position:fixed;z-index:60;pointer-events:none;max-width:280px;padding:6px 10px;border-radius:8px;" +
					"font-size:12px;line-height:1.35;color:#f5f5f5;background:rgba(20,22,28,.96);" +
					"border:1px solid rgba(255,255,255,.1);box-shadow:0 10px 25px rgba(0,0,0,.45);display:none",
			);
			document.body.appendChild(floatTip);
		}
		return floatTip;
	}

	function placeFloatTip(x, y) {
		const tip = getFloatTip();
		const pad = 14;
		let left = x + pad;
		let top = y + pad;
		const r = tip.getBoundingClientRect();
		if (left + r.width > window.innerWidth - 8) left = x - r.width - pad;
		if (top + r.height > window.innerHeight - 8) top = y - r.height - pad;
		tip.style.left = `${Math.max(8, left)}px`;
		tip.style.top = `${Math.max(8, top)}px`;
	}

	let tipOwner = null;
	document.addEventListener("pointerover", (e) => {
		const owner = e.target.closest && e.target.closest("[data-tip]");
		if (!owner || !owner.dataset.tip || owner.closest(".js-chart")) return;
		tipOwner = owner;
		const tip = getFloatTip();
		tip.textContent = owner.dataset.tip;
		tip.style.display = "block";
		placeFloatTip(e.clientX, e.clientY);
	});
	document.addEventListener("pointermove", (e) => {
		if (tipOwner) {
			if (!tipOwner.contains(e.target) || !document.body.contains(tipOwner)) {
				tipOwner = null;
				getFloatTip().style.display = "none";
				return;
			}
			placeFloatTip(e.clientX, e.clientY);
		}
	});
	document.addEventListener("htmx:beforeSwap", () => {
		tipOwner = null;
		if (floatTip) floatTip.style.display = "none";
	});

	// --- Gráficos de linha -----------------------------------------------------

	let activeChart = null;

	function chartData(root) {
		if (!root._chart) {
			try {
				root._chart = JSON.parse(root.dataset.chart);
			} catch {
				root._chart = null;
			}
		}
		return root._chart;
	}

	function hideChart(root) {
		if (!root) return;
		const guide = root.querySelector(".js-chart-guide");
		if (guide) guide.setAttribute("visibility", "hidden");
		const dots = root.querySelector(".js-chart-dots");
		if (dots) dots.replaceChildren();
		const tip = root.querySelector(".js-chart-tip");
		if (tip) tip.classList.add("hidden");
	}

	function seriesRow(color, dashed, label, value, extra) {
		const row = el("div", "display:flex;align-items:center;gap:8px;margin-top:3px;white-space:nowrap");
		row.appendChild(
			el(
				"span",
				dashed
					? `display:inline-block;width:10px;border-top:2px dashed ${color};opacity:.7`
					: `display:inline-block;width:8px;height:8px;border-radius:9999px;background:${color}`,
			),
		);
		row.appendChild(el("span", `flex:1;color:${dashed ? "#a3a3a3" : "#d4d4d4"}`, label));
		row.appendChild(el("b", "font-variant-numeric:tabular-nums;color:#fff", value));
		if (extra) row.appendChild(extra);
		return row;
	}

	function deltaBadge(cur, prev) {
		let text;
		let color = "#a3a3a3";
		if (prev === 0 && cur === 0) text = "= 0%";
		else if (prev === 0) {
			text = "novo";
			color = "#6ee7b7";
		} else {
			const pct = ((cur - prev) / prev) * 100;
			if (Math.abs(pct) < 0.05) text = "= 0%";
			else {
				text = `${pct > 0 ? "▲" : "▼"} ${fmt(Math.abs(pct), 1)}%`;
				color = pct > 0 ? "#6ee7b7" : "#fca5a5";
			}
		}
		return el("span", `font-size:11px;font-weight:600;color:${color}`, text);
	}

	function showChart(root, e) {
		const data = chartData(root);
		const svg = root.querySelector("svg");
		if (!data || !svg || !data.tips || !data.tips.length) return;

		const ctm = svg.getScreenCTM();
		if (!ctm) return;
		const pt = svg.createSVGPoint();
		pt.x = e.clientX;
		pt.y = e.clientY;
		const p = pt.matrixTransform(ctm.inverse());

		const n = data.tips.length;
		const plotW = data.width - data.padL - data.padR;
		const step = n > 1 ? plotW / (n - 1) : 0;
		let i = n > 1 ? Math.round((p.x - data.padL) / step) : 0;
		i = Math.max(0, Math.min(n - 1, i));
		const x = n > 1 ? data.padL + step * i : data.padL + plotW / 2;

		const guide = root.querySelector(".js-chart-guide");
		guide.setAttribute("x1", x);
		guide.setAttribute("x2", x);
		guide.setAttribute("visibility", "visible");

		const dots = root.querySelector(".js-chart-dots");
		const padT = Number(dots.dataset.padT);
		const plotH = Number(dots.dataset.plotH);
		const max = Number(dots.dataset.max) || 1;
		dots.replaceChildren();

		const tip = root.querySelector(".js-chart-tip");
		tip.replaceChildren(el("div", "font-weight:600;color:#fff;margin-bottom:2px", data.tips[i]));

		const main = data.series.filter((s) => !s.dashed);
		const prev = data.series.filter((s) => s.dashed);

		for (const s of data.series) {
			const v = s.values[i];
			if (v === undefined) continue;
			const c = document.createElementNS(SVG_NS, "circle");
			c.setAttribute("cx", x);
			c.setAttribute("cy", padT + plotH - (v / max) * plotH);
			c.setAttribute("r", s.dashed ? 3 : 4);
			c.setAttribute("fill", s.dashed ? "transparent" : s.color);
			c.setAttribute("stroke", s.dashed ? s.color : "rgba(20,22,28,1)");
			c.setAttribute("stroke-width", 2);
			dots.appendChild(c);
		}

		for (const s of main) {
			const v = s.values[i];
			if (v === undefined) continue;
			const pair = prev.find((d) => d.color === s.color);
			const pv = pair ? pair.values[i] : undefined;
			const extra = pv !== undefined ? deltaBadge(v, pv) : null;
			tip.appendChild(seriesRow(s.color, false, s.label, fmt(v, s.decimals || 0), extra));
		}
		if (prev.some((s) => s.values[i] !== undefined)) {
			const head = prev.find((s) => s.values[i] !== undefined);
			const when = head.tips && head.tips[i] ? head.tips[i] : "período anterior";
			tip.appendChild(
				el(
					"div",
					"margin-top:6px;padding-top:5px;border-top:1px solid rgba(255,255,255,.08);font-size:11px;color:#a3a3a3",
					`Anterior · ${when}`,
				),
			);
			for (const s of prev) {
				const v = s.values[i];
				if (v === undefined) continue;
				tip.appendChild(seriesRow(s.color, true, s.label.replace(/ \(anterior\)$/, ""), fmt(v, s.decimals || 0)));
			}
		}

		tip.classList.remove("hidden");
		const rootW = root.clientWidth;
		const px = (x / data.width) * rootW;
		const tipW = tip.offsetWidth;
		let left = px + 14;
		if (left + tipW > rootW) left = px - tipW - 14;
		tip.style.left = `${Math.max(0, left)}px`;
		tip.style.top = "8px";
	}

	document.addEventListener("pointermove", (e) => {
		const root = e.target.closest && e.target.closest(".js-chart");
		if (root !== activeChart) {
			hideChart(activeChart);
			activeChart = root;
		}
		if (root) showChart(root, e);
	});
	document.addEventListener("pointerdown", (e) => {
		const root = e.target.closest && e.target.closest(".js-chart");
		if (root) {
			activeChart = root;
			showChart(root, e);
		} else if (activeChart) {
			hideChart(activeChart);
			activeChart = null;
		}
	});
	document.addEventListener("pointerleave", () => {
		hideChart(activeChart);
		activeChart = null;
	});

	// --- Tempo real (SSE) ------------------------------------------------------

	let source = null;
	let retryTimer = 0;
	let retryDelay = 2000;

	const eventsURL = () => document.getElementById("stats-live")?.dataset.events;

	function setConn(text, color) {
		const node = document.getElementById("stats-conn");
		if (!node) return;
		node.textContent = text;
		node.style.color = color;
	}

	function disconnect() {
		clearTimeout(retryTimer);
		if (source) source.close();
		source = null;
	}

	// Recarrega um trecho na página e na busca em que ele está. Desiste se o
	// usuário trocou de página/busca nesse meio-tempo ou está usando o teclado
	// dentro dele.
	const refreshing = new Set();
	async function refresh(id) {
		const node = document.getElementById(id);
		const url = node && node.dataset.url;
		if (!url || refreshing.has(id)) return;
		refreshing.add(id);
		try {
			const res = await fetch(url, { headers: { "HX-Request": "true" }, cache: "no-store" });
			if (!res.ok || res.redirected) return;
			const html = await res.text();
			const busy =
				!node.isConnected || node.classList.contains("htmx-request") || node.querySelector(":focus-visible, .htmx-request");
			if (busy || node._html === html) return;
			const scroll = node.querySelector(".overflow-x-auto")?.scrollLeft || 0;
			node.outerHTML = html;
			const fresh = document.getElementById(id);
			if (!fresh) return;
			fresh._html = html;
			htmx.process(fresh);
			const box = fresh.querySelector(".overflow-x-auto");
			if (box) box.scrollLeft = scroll;
			if (tipOwner && !tipOwner.isConnected) {
				tipOwner = null;
				getFloatTip().style.display = "none";
			}
		} catch {
			// Sem rede: o próximo evento tenta de novo.
		} finally {
			refreshing.delete(id);
		}
	}

	const sections = { "acessos-site": "access-site", "acessos-stream": "access-stream", bans: "access-bans-list" };

	function connect() {
		disconnect();
		const url = eventsURL();
		// Aba oculta não consome a VPS; ao voltar, reconecta e atualiza tudo.
		if (!url || document.hidden) return;
		const es = new EventSource(url);
		source = es;
		es.onopen = () => {
			retryDelay = 2000;
			setConn("● Em tempo real", "#6ee7b7");
			for (const id of Object.values(sections)) refresh(id);
		};
		es.addEventListener("ao-vivo", (e) => {
			const live = document.getElementById("stats-live");
			if (live) live.innerHTML = e.data;
		});
		for (const [name, id] of Object.entries(sections)) es.addEventListener(name, () => refresh(id));
		es.onerror = () => {
			if (source !== es) return;
			setConn("Reconectando…", "#fcd34d");
			// Resposta de erro (ex.: 502 no deploy) encerra o EventSource de vez.
			if (es.readyState === EventSource.CLOSED) {
				clearTimeout(retryTimer);
				retryTimer = setTimeout(connect, retryDelay);
				retryDelay = Math.min(retryDelay * 2, 60000);
			}
		};
	}
	window.sdmStatsConnect = connect;
	connect();
	document.addEventListener("visibilitychange", connect);
	// Navegação via hx-boost para fora do painel.
	document.addEventListener("htmx:afterSettle", () => {
		if (source && !eventsURL()) disconnect();
	});

	// --- Banimento a partir de uma linha dos acessos ---------------------------

	function openBanDialog(btn) {
		const dialog = document.getElementById("ban-dialog");
		if (!dialog) return;
		const d = btn.dataset;
		const options = [
			["ip", d.banIp, `Só este IP: ${d.banIp}`],
			["agent", d.banAgent, `Todos com este agente, em qualquer IP: ${d.banAgent}`],
			["range", d.banRange, `A faixa ${d.banRange}`],
			["region", d.banRegion, `Todo o estado: ${d.banRegionName} (${d.banRegion})`],
			["region", d.banCountry, `Todo o país: ${d.banCountryName} (${d.banCountry})`],
		].filter(([, value]) => value);

		const form = dialog.querySelector("form");
		form.reset();
		dialog.querySelector("[data-ban-options]").replaceChildren(
			...options.map(([kind, value, text], i) => {
				const label = el("label", "display:flex;align-items:center;gap:8px;cursor:pointer");
				const input = document.createElement("input");
				input.type = "radio";
				input.name = "alvo";
				input.value = `${kind}|${value}`;
				input.defaultChecked = i === 0;
				label.append(input, el("span", "overflow-wrap:anywhere", text));
				return label;
			}),
		);
		form.elements.site.checked = d.banKind === "site";
		form.elements.stream.checked = d.banKind === "stream";
		dialog.showModal();
	}

	document.addEventListener("click", (e) => {
		const btn = e.target.closest && e.target.closest("[data-ban-open]");
		if (btn) openBanDialog(btn);
		else if (e.target.id === "ban-dialog" || (e.target.closest && e.target.closest("[data-ban-close]"))) {
			document.getElementById("ban-dialog")?.close();
		}
	});
	document.addEventListener("htmx:afterRequest", (e) => {
		const dialog = document.getElementById("ban-dialog");
		if (!dialog || !dialog.contains(e.target)) return;
		dialog.close();
		// O resultado (inclusive erro) aparece no quadro de banimentos.
		document.getElementById("access-bans")?.scrollIntoView({ block: "center" });
	});
})();
