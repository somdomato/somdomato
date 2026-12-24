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
}
