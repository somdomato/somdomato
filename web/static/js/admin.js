// Reexecutado a cada troca via hx-boost (navegação e envio de formulários do
// painel trocam o <body>, e este <script> vem junto): os listeners são todos
// delegados em document/body, então basta registrá-los uma vez.
(() => {
	if (window.sdmAdminInit) {
		return;
	}
	window.sdmAdminInit = true;

	// Substitui o confirm() nativo do navegador por um <dialog> estilizado
	// (ver #confirm-dialog em pages/admin/shell.templ) para qualquer elemento
	// com hx-confirm no painel admin.
	document.body.addEventListener("htmx:confirm", (evt) => {
		if (!evt.detail.question) {
			return;
		}
		evt.preventDefault();

		const dialog = document.getElementById("confirm-dialog");
		if (!dialog) {
			evt.detail.issueRequest(true);
			return;
		}
		document.getElementById("confirm-dialog-text").textContent = evt.detail.question;

		const yesBtn = dialog.querySelector("[data-confirm-yes]");
		const noBtn = dialog.querySelector("[data-confirm-no]");

		const onYes = () => dialog.close("yes");
		const onNo = () => dialog.close("no");
		const onClose = () => {
			yesBtn.removeEventListener("click", onYes);
			noBtn.removeEventListener("click", onNo);
			if (dialog.returnValue === "yes") {
				evt.detail.issueRequest(true);
			}
		};

		const onBackdropClick = (e) => {
			if (e.target === dialog) {
				dialog.close("no");
			}
		};

		yesBtn.addEventListener("click", onYes);
		noBtn.addEventListener("click", onNo);
		dialog.addEventListener("click", onBackdropClick);
		dialog.addEventListener(
			"close",
			() => {
				dialog.removeEventListener("click", onBackdropClick);
				onClose();
			},
			{ once: true },
		);

		dialog.showModal();
	});

	// Modal de edição de música (ver #song-edit-dialog em pages/admin/shell.templ
	// e SongEditFields em pages/admin/songs.templ): abre quando o htmx termina
	// de trocar o conteúdo do diálogo (clique em "Editar" na lista) e fecha no
	// clique fora/botão de fechar ou quando o servidor confirma o salvamento
	// (evento "songSaved", disparado via header HX-Trigger).
	// O <dialog> é recriado a cada troca de <body>, por isso é buscado na hora.
	(() => {
		const songDialog = () => document.getElementById("song-edit-dialog");

		document.body.addEventListener("htmx:afterSwap", (evt) => {
			if (evt.detail.target && evt.detail.target.id === "song-edit-dialog-content") {
				songDialog()?.showModal();
			}
		});

		document.addEventListener("click", (evt) => {
			const dialog = songDialog();
			if (!dialog || !dialog.contains(evt.target)) {
				return;
			}
			if (evt.target === dialog || evt.target.closest("[data-modal-close]")) {
				dialog.close();
			}
		});

		document.body.addEventListener("songSaved", () => {
			songDialog()?.close();
		});
	})();

	// O <input type="file"> da capa fica escondido (sr-only) atrás de um botão
	// estilizado; mostra o nome do arquivo escolhido logo abaixo para dar
	// retorno antes de clicar em "Enviar capa".
	document.addEventListener("change", (evt) => {
		const input = evt.target;
		if (!(input instanceof HTMLInputElement) || !input.matches("[data-cover-input]")) {
			return;
		}
		const name = input.closest("section")?.querySelector("[data-cover-name]");
		if (!name) {
			return;
		}
		const file = input.files && input.files[0];
		name.textContent = file ? `Selecionado: ${file.name}` : "";
		name.classList.toggle("hidden", !file);
	});

})();
