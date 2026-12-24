// Conta do ouvinte: o servidor manda o evento "sdmConta" quando alguém entra,
// sai ou troca o avatar. O botão do cabeçalho se atualiza sozinho (hx-trigger);
// aqui só falta reconectar o chat, que é um iframe de outro domínio e busca a
// conta ao carregar (GET /conta/chat-token).
if (!window.__sdmConta) {
	window.__sdmConta = true;
	document.addEventListener("sdmConta", (evt) => {
		if (!evt.detail?.chat) return;
		const frame = document.querySelector("#chat-embed iframe");
		if (frame) frame.src = frame.getAttribute("src");
	});

	// A resposta de um formulário troca o painel inteiro e o servidor nunca
	// devolve a senha: num erro, repõe aqui o que a pessoa tinha digitado.
	const passwords = 'input[type="password"]';
	document.addEventListener("htmx:beforeSwap", (evt) => {
		const form = evt.detail.requestConfig?.elt;
		if (!evt.detail.target?.matches?.('[data-panel="conta"]') || !form?.matches?.("form")) return;
		const action = form.getAttribute("action");
		const typed = [...form.querySelectorAll(passwords)].map((input) => [input.name, input.value]);
		if (!typed.length) return;
		const panel = evt.detail.target.parentElement;
		document.addEventListener("htmx:afterSwap", () => {
			const next = panel.querySelector(`[data-panel="conta"] form[action="${action}"]`);
			for (const [name, value] of typed) {
				const input = next?.querySelector(`${passwords}[name="${name}"]`);
				if (input) input.value = value;
			}
		}, { once: true });
	});
}
