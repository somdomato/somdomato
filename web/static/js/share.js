// Popover de compartilhar (capa/título atual + próxima faixa): busca dados
// frescos em /api/now-playing na hora de abrir, monta os links de
// WhatsApp/Facebook/X e o botão de copiar — sem depender do fragmento SSE
// do player, que só cobre a faixa que já começou a tocar.
document.querySelectorAll("[data-share]").forEach((root) => {
	// Reexecutado a cada navegação via hx-boost (ver guarda em player.js).
	if (window.sdmShareRoot?.isConnected) return;
	window.sdmShareRoot = root;

	// Lido a cada uso (não guardado numa const) porque a troca de rádio
	// (GenreSwitcher, ver player.js) atualiza root.dataset.genre em vez de
	// recriar este elemento — uma const capturaria só o gênero do load
	// inicial da página.
	const genre = () => root.dataset.genre;
	const popover = root.querySelector("[data-share-popover]");
	if (!popover) return;

	const nowTitleEl = popover.querySelector("[data-share-now-title]");
	const nowArtistEl = popover.querySelector("[data-share-now-artist]");
	const pickNowInput = popover.querySelector("[data-share-pick-now]");
	const pickNextInput = popover.querySelector("[data-share-pick-next]");
	const nextRow = popover.querySelector("[data-share-next-row]");
	const nextTitleEl = popover.querySelector("[data-share-next-title]");
	const nextArtistEl = popover.querySelector("[data-share-next-artist]");
	const copyBtn = popover.querySelector("[data-share-copy]");
	const copyLabel = popover.querySelector("[data-share-copy-label]");
	const whatsappLink = popover.querySelector("[data-share-whatsapp]");
	const facebookLink = popover.querySelector("[data-share-facebook]");
	const xLink = popover.querySelector("[data-share-x]");

	const playerRoot = document.querySelector("[data-player]");
	// Também lido a cada uso: a troca de rádio atualiza
	// playerRoot.dataset.radioName (ver sdm:genre-changed em player.js) sem
	// recriar o elemento.
	const radioName = () => playerRoot?.dataset.radioName || "Som do Mato";

	// A stream "geral" é a raiz do site — só as demais levam ?genre= na URL
	// compartilhada (mesma regra do og:url gerado no servidor, ver
	// shareURL em layout.templ). ?musica=<id> dá a cada faixa uma URL
	// própria: o WhatsApp guarda a prévia por URL, e com a raiz fixa
	// reaproveitava sempre a da primeira vez (às vezes sem capa). O servidor
	// usa o id para montar título e capa da prévia daquela música.
	const shareURL = (track) => {
		const url = new URL("/", window.location.origin);
		const g = genre();
		if (g !== "geral") url.searchParams.set("genre", g);
		if (track?.id) url.searchParams.set("musica", String(track.id));
		return url.toString();
	};

	// Compartilha só a faixa escolhida (atual OU próxima) — nunca as duas
	// juntas, para o texto não ficar ambíguo sobre qual delas o link leva a ouvir.
	//
	// Prefixo 🌳🎶 (árvore, símbolo da rádio, + notas musicais) como emoji
	// nativo do sistema. Escrito como escape \u{...} para não depender da
	// codificação com que o .js é servido/lido — emoji literal no fonte já
	// virou "�" quando o arquivo foi decodificado sem UTF-8.
	const SHARE_PREFIX = "\u{1F333}\u{1F3B6}";
	const buildShareText = (track, isNext) => {
		const verb = isNext ? "vai tocar a seguir na" : "está tocando agora na";
		return `${SHARE_PREFIX} ${track.title} – ${track.artist} ${verb} ${radioName()}`;
	};

	const pickedTrack = (now, next) => (pickNextInput?.checked && next ? next : now);

	let resetLabelTimeout;
	let closeTimeout;
	const resetCopyLabel = () => {
		copyLabel.textContent = "Copiar link";
	};

	// Fecha o popover depois de compartilhar. hidePopover() lança se o
	// popover já estiver fechado, daí a checagem de :popover-open.
	const closePopover = () => {
		if (popover.matches(":popover-open")) popover.hidePopover();
	};

	const applyShareTargets = (now, next) => {
		const track = pickedTrack(now, next);
		const url = shareURL(track);
		const text = buildShareText(track, track === next);
		const fullMessage = `${text}\n${url}`;

		// api.whatsapp.com/send direto, não wa.me: o redirect do wa.me
		// recodifica o texto e troca emoji fora do BMP (🌳🎶) por U+FFFD
		// ("�"), o que também estraga a prévia do link no WhatsApp.
		whatsappLink.href = `https://api.whatsapp.com/send?text=${encodeURIComponent(fullMessage)}`;
		facebookLink.href = `https://www.facebook.com/sharer/sharer.php?u=${encodeURIComponent(url)}&quote=${encodeURIComponent(text)}`;
		xLink.href = `https://twitter.com/intent/tweet?text=${encodeURIComponent(text)}&url=${encodeURIComponent(url)}`;

		copyBtn.onclick = async () => {
			window.clearTimeout(resetLabelTimeout);
			try {
				await navigator.clipboard.writeText(fullMessage);
				copyLabel.textContent = "Copiado!";
				// Pequeno atraso para o "Copiado!" ficar visível antes de fechar.
				window.clearTimeout(closeTimeout);
				closeTimeout = window.setTimeout(closePopover, 700);
			} catch {
				copyLabel.textContent = "Não foi possível copiar";
			}
			resetLabelTimeout = window.setTimeout(resetCopyLabel, 1800);
		};
	};

	let lastNow = { title: radioName(), artist: "" };
	let lastNext = null;

	const loadNowPlaying = async () => {
		pickNowInput.checked = true;

		try {
			const res = await fetch(`/api/now-playing?genre=${encodeURIComponent(genre())}`);
			if (!res.ok) throw new Error(`status ${res.status}`);
			const data = await res.json();

			nowTitleEl.textContent = data.now.title;
			nowArtistEl.textContent = data.now.artist;

			if (data.next) {
				nextTitleEl.textContent = data.next.title;
				nextArtistEl.textContent = data.next.artist;
				nextRow.classList.remove("hidden");
			} else {
				nextRow.classList.add("hidden");
			}

			lastNow = data.now;
			lastNext = data.next || null;
			applyShareTargets(lastNow, lastNext);
		} catch {
			lastNow = { title: radioName(), artist: "" };
			lastNext = null;
			nowTitleEl.textContent = radioName();
			nowArtistEl.textContent = "";
			nextRow.classList.add("hidden");
			applyShareTargets(lastNow, lastNext);
		}
	};

	// Os links abrem em nova aba (target=_blank); o clique segue normalmente
	// e o popover fecha na página atual.
	[whatsappLink, facebookLink, xLink].forEach((link) => {
		link?.addEventListener("click", closePopover);
	});

	pickNowInput.addEventListener("change", () => applyShareTargets(lastNow, lastNext));
	pickNextInput.addEventListener("change", () => applyShareTargets(lastNow, lastNext));

	popover.addEventListener("toggle", (event) => {
		if (event.newState === "open") {
			window.clearTimeout(closeTimeout);
			window.clearTimeout(resetLabelTimeout);
			resetCopyLabel();
			loadNowPlaying();
		}
	});
});
