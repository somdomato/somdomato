// Abre/fecha os <dialog> nativos do rodapé (Termos de uso, Privacidade,
// Contato — ver templates/layout.templ) por delegação de evento, já que os
// modais podem ser reabertos várias vezes na mesma página (htmx boost não
// recarrega o footer entre navegações).
//
// O modal fica centralizado no centro real da tela (--modal-top = metade de
// window.innerHeight), não no centro do espaço abaixo do header — centrar
// nesse espaço em vez do viewport inteiro empurra o modal visivelmente para
// baixo (metade da altura do header) e foi percebido como "recuado para
// baixo" mesmo depois de dar respiro nas bordas. Para não ficar por cima do
// header (que muda de altura com o player/vinheta ligados), --modal-max-h é
// reduzida — nunca deslocada — até caber no menor dos dois espaços entre o
// centro e cada borda (header/rodapé da tela), mantendo o modal simétrico
// em volta do centro real mesmo quando precisa encolher.
function positionModal(dialog) {
	const header = document.getElementById("site-header");
	const headerBottom = header ? Math.ceil(header.getBoundingClientRect().bottom) : 64;
	const gap = 16;
	const availableTop = Math.max(headerBottom, 0) + gap;
	const availableBottom = window.innerHeight - gap;
	const center = window.innerHeight / 2;
	const halfHeight = Math.max(Math.min(center - availableTop, availableBottom - center), 0);
	dialog.style.setProperty("--modal-top", `${center}px`);
	dialog.style.setProperty("--modal-max-h", `${halfHeight * 2}px`);
}

document.body.addEventListener("click", (evt) => {
	const opener = evt.target.closest("[data-modal-open]");
	if (opener) {
		const dialog = document.getElementById(opener.dataset.modalOpen);
		if (dialog) {
			positionModal(dialog);
			dialog.showModal();
		}
		return;
	}

	const closer = evt.target.closest("[data-modal-close]");
	if (closer) {
		closer.closest("dialog")?.close();
	}
});

document.querySelectorAll("dialog[data-modal]").forEach((dialog) => {
	dialog.addEventListener("click", (evt) => {
		if (evt.target === dialog) {
			dialog.close();
		}
	});
});

window.addEventListener("resize", () => {
	document.querySelectorAll("dialog[data-modal][open]").forEach(positionModal);
});

// Modais de Pedidos/Enviar (pedidosModal/enviarModal em templates/layout.templ):
// rota paralela às páginas /pedidos e /enviar. Os links com data-modal-link
// continuam sendo links normais (href real) — sem JS, com Ctrl/Cmd/Shift,
// botão do meio ou já estando na própria página, a navegação acontece como
// sempre. No clique simples, o modal abre no lugar e o painel é carregado de
// data-modal-src na primeira abertura. O listener é de captura no document
// para rodar antes do hx-boost do header (que também intercepta o clique).
// O guard evita listeners duplicados quando o hx-boost reexecuta o script.
if (!window.__sdmRemoteModals) {
	window.__sdmRemoteModals = true;

	const desktop = window.matchMedia("(min-width: 640px)");

	const focusSearch = (dialog) => {
		if (!desktop.matches) return; // no celular, não abre o teclado sozinho
		dialog.querySelector('[data-modal-body] input[type="search"]')?.focus();
	};

	const showLoadError = (dialog, query) => {
		const body = dialog.querySelector("[data-modal-body]");
		body.innerHTML = "";
		const box = document.createElement("div");
		box.className = "flex flex-col items-center gap-3 px-4 py-10 text-center text-sm text-neutral-400";
		box.textContent = "Não foi possível carregar agora.";
		const retry = document.createElement("button");
		retry.type = "button";
		retry.className = "rounded-full bg-brand-600 px-4 py-1.5 text-xs font-medium text-white transition hover:bg-brand-500";
		retry.textContent = "Tentar de novo";
		retry.addEventListener("click", () => loadPanel(dialog, query));
		box.appendChild(retry);
		body.appendChild(box);
	};

	const loadPanel = (dialog, query) => {
		const body = dialog.querySelector("[data-modal-body]");
		let url = dialog.dataset.modalSrc;
		if (query) url += "?q=" + encodeURIComponent(query);
		dialog.dataset.loaded = "loading";
		return htmx
			.ajax("GET", url, { target: body, swap: "innerHTML" })
			.catch(() => {})
			.then(() => {
				if (body.querySelector("[data-panel]")) {
					dialog.dataset.loaded = "true";
					focusSearch(dialog);
				} else {
					delete dialog.dataset.loaded;
					showLoadError(dialog, query);
				}
			});
	};

	const openRemoteModal = (dialog, query) => {
		document.querySelectorAll("dialog[data-modal][open]").forEach((d) => {
			if (d !== dialog) d.close();
		});
		positionModal(dialog);
		if (!dialog.open) dialog.showModal();

		const state = dialog.dataset.loaded;
		if (!state) {
			loadPanel(dialog, query);
			return;
		}
		if (state !== "true") return;
		const input = dialog.querySelector('[data-modal-body] input[type="search"]');
		if (input) {
			if (query && input.value !== query) {
				input.value = query;
				htmx.trigger(input.form, "search");
			} else if (input.value.trim() && dialog.querySelector('[data-panel="pedidos"]')) {
				// O painel de pedidos fica carregado entre aberturas: refaz a
				// busca (local, barata) para não exibir resultados velhos —
				// ex.: "Nenhuma música encontrada" logo após baixar a música
				// pelo modal de envio. O de envio não refaz (consulta o Deezer).
				htmx.trigger(input.form, "search");
			}
		}
		focusSearch(dialog);
	};

	// Pedido aceito / download iniciado dentro do modal: o servidor manda
	// HX-Trigger "sdmModalDone" (ver respondToast em
	// api/internal/httpserver/toast.go) só no sucesso e só quando o aviso
	// (toast.js, evento "sdmToast" na mesma resposta) vai aparecer, então o
	// modal fecha e a confirmação fica no aviso. Nas páginas /pedidos e
	// /enviar (fora de um <dialog>) nada acontece aqui.
	document.addEventListener("sdmModalDone", (evt) => {
		const dialog = evt.target.closest?.("dialog[data-modal-src]");
		if (!dialog?.open) return;
		dialog.close();
	});

	document.addEventListener(
		"click",
		(evt) => {
			const link = evt.target.closest("a[data-modal-link]");
			if (!link || !window.htmx) return;
			if (evt.button !== 0 || evt.metaKey || evt.ctrlKey || evt.shiftKey || evt.altKey) return;
			// Já na página equivalente (ex.: /pedidos), sem termo a repassar:
			// deixa navegar normalmente em vez de abrir um modal duplicado.
			if (link.pathname === location.pathname && !link.dataset.modalQuery) return;
			const dialog = document.getElementById(link.dataset.modalLink);
			if (!dialog || !dialog.dataset.modalSrc) return;
			evt.preventDefault();
			evt.stopImmediatePropagation();
			openRemoteModal(dialog, link.dataset.modalQuery || "");
		},
		true,
	);
}
