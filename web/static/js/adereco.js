// Adereço do logo em datas comemorativas. O servidor já entrega a página com
// o adereço certo; aqui só cuidamos de quem deixa a rádio aberta por dias: na
// hora marcada (data-check-at, meia-noite de Brasília) perguntamos de novo e
// trocamos a imagem no lugar, sem recarregar nem interromper a música.
(function () {
	const MAX_TIMEOUT = 2 ** 31 - 1; // acima disso o setTimeout dispara na hora
	const RETRY_MS = 60 * 1000;
	let timer = 0;
	let notBefore = 0;

	const logos = () => document.querySelectorAll("[data-logo]");

	function schedule() {
		clearTimeout(timer);
		const checkAt = Number(document.querySelector("[data-logo]")?.dataset.checkAt);
		if (!checkAt) return;
		// notBefore evita consultas em sequência com o relógio do aparelho adiantado.
		const wait = Math.max(checkAt, notBefore) - Date.now();
		if (wait <= 0) refresh();
		else timer = setTimeout(schedule, Math.min(wait, MAX_TIMEOUT));
	}

	async function refresh() {
		notBefore = Date.now() + RETRY_MS;
		try {
			const res = await fetch("/adereco", { cache: "no-store" });
			if (res.ok) apply(await res.json());
		} catch {
			// sem rede: tenta de novo em RETRY_MS
		}
		schedule();
	}

	function apply({ src, checkAt }) {
		for (const logo of logos()) {
			logo.dataset.checkAt = checkAt;
			let img = logo.querySelector(".logo-adereco");
			if (!src) {
				img?.remove();
				continue;
			}
			if (!img) {
				img = document.createElement("img");
				img.className = "logo-adereco";
				img.alt = "";
				img.setAttribute("aria-hidden", "true");
				logo.append(img);
			}
			if (img.getAttribute("src") !== src) img.src = src;
		}
	}

	document.addEventListener("DOMContentLoaded", schedule);
	// O hx-boost troca o <body>, e o "voltar" restaura uma cópia antiga dele.
	document.addEventListener("htmx:afterSettle", schedule);
	document.addEventListener("htmx:historyRestore", schedule);
	// Timers atrasam com o aparelho suspenso: confere ao voltar para a aba.
	document.addEventListener("visibilitychange", () => {
		if (!document.hidden) schedule();
	});
})();
