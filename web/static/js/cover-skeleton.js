// Skeleton das capas (ver .cover / .cover-img em css/input.css): marca cada
// capa como .is-loaded quando a imagem chega, para o brilho parar e a capa
// entrar com fade. Carregado no <head> (síncrono, antes de qualquer <img>)
// para que os listeners em fase de captura peguem até as imagens do
// primeiro paint — "load"/"error" não borbulham, mas passam pela captura.
// Também cobre o conteúdo trocado via HTMX/SSE e o header recriado por
// player.js, sem precisar religar nada: tudo é delegado em document.
// .is-instant (capa já em cache) desliga a transição — ver input.css.
(function () {
	var FALLBACK = "/static/images/logotipo.svg";
	document.documentElement.classList.add("covers-js");

	function targetOf(img) {
		if (img.classList.contains("cover-img")) return img;
		var parent = img.parentElement;
		return parent && parent.classList.contains("cover") ? parent : null;
	}

	// URLs que já carregaram nesta página: como os blocos da home são
	// recriados inteiros a cada evento SSE (innerHTML), sem isso toda capa já
	// em cache piscaria o skeleton + fade a cada atualização.
	var seen = new Set();

	function markLoaded(img, instant) {
		var target = targetOf(img);
		if (!target) return;
		if (instant) target.classList.add("is-instant");
		target.classList.add("is-loaded");
	}

	function onLoad(event) {
		var img = event.target;
		if (img.tagName !== "IMG") return;
		seen.add(img.src);
		markLoaded(img, false);
	}

	// Capa quebrada (URL externa fora do ar, arquivo removido): troca uma única
	// vez pelo logotipo padrão — o mesmo cover.DefaultCover do servidor — em
	// vez de deixar o skeleton girando para sempre ou o ícone de imagem quebrada.
	function onError(event) {
		var img = event.target;
		if (img.tagName !== "IMG" || !targetOf(img)) return;
		if (!img.dataset.coverFallback) {
			img.dataset.coverFallback = "1";
			img.src = FALLBACK;
			return;
		}
		markLoaded(img);
	}

	function check(img) {
		if ((img.complete && img.naturalWidth > 0) || seen.has(img.src)) markLoaded(img, true);
	}

	// Capas inseridas (parser, swap do HTMX/SSE, header do player.js) que já
	// estão em cache aparecem na hora, sem skeleton nem transição — o
	// callback roda como microtask, antes do próximo paint.
	new MutationObserver(function (mutations) {
		for (var i = 0; i < mutations.length; i++) {
			var added = mutations[i].addedNodes;
			for (var j = 0; j < added.length; j++) {
				var node = added[j];
				if (node.nodeType !== 1) continue;
				if (node.tagName === "IMG") check(node);
				else if (node.firstElementChild) node.querySelectorAll(".cover > img, img.cover-img").forEach(check);
			}
		}
	}).observe(document.documentElement, { childList: true, subtree: true });

	document.addEventListener("load", onLoad, true);
	document.addEventListener("error", onError, true);
})();
