// Convite para instalar o app no celular (InstallBanner e InstallModal em
// templates/install.templ). Carregado no <head>, antes do <body>: o estado
// vai para classes/atributos do <html>, que decidem no CSS (css/app.css) o
// que aparece. Assim o banner não pisca ao abrir a página e o estado
// sobrevive ao hx-boost, que troca o <body> inteiro.
//
//  html.is-standalone          aberto pelo ícone do app
//  html.show-install           mostra o banner
//  html.can-install            o navegador oferece instalação com um toque
//  html.in-app-browser         navegador interno do Instagram, Facebook...
//  html[data-install-platform] ios | android (qual guia mostrar)
//  html[data-ios-browser]      safari27 | safari26 | safari | outro
(() => {
	if (window.sdmInstall) return;
	window.sdmInstall = true;

	const root = document.documentElement;
	const ua = navigator.userAgent;
	const ios = /iP(hone|od|ad)/.test(ua) || (navigator.platform === "MacIntel" && navigator.maxTouchPoints > 1);
	const android = /Android/i.test(ua);
	const standalone = window.matchMedia("(display-mode: standalone)").matches || navigator.standalone === true;

	const DISMISS_KEY = "sdm-install-dismissed";
	const INSTALLED_KEY = "sdm-install-done";
	const DISMISS_MS = 14 * 24 * 60 * 60 * 1000;
	// localStorage pode lançar erro (cookies bloqueados): trata como vazio.
	const store = {
		get: (k) => {
			try {
				return localStorage.getItem(k);
			} catch {
				return null;
			}
		},
		set: (k, val) => {
			try {
				val === null ? localStorage.removeItem(k) : localStorage.setItem(k, val);
			} catch {}
		},
	};

	// Conta a instalação em /admin/estatisticas. O iOS não tem o evento
	// appinstalled, então abrir pelo ícone também avisa; o servidor conta cada
	// visitante uma vez só. Sem confirmação, tenta de novo na próxima abertura.
	const REPORTED_KEY = "sdm-install-reported";
	const reportInstall = () => {
		if (store.get(REPORTED_KEY)) return;
		const platform = ios ? "ios" : android ? "android" : "desktop";
		fetch(`/track/install?platform=${platform}`, { method: "POST", keepalive: true })
			.then((res) => res.ok && store.set(REPORTED_KEY, "1"))
			.catch(() => {});
	};

	if (standalone) {
		root.classList.add("is-standalone");
		reportInstall();
		// Quem instalou quer o app: a home aberta dentro dele (ex.: link
		// compartilhado capturado pelo Android) vira a tela do app.
		if (location.pathname === "/") {
			const genre = new URLSearchParams(location.search).get("genre");
			location.replace("/app" + (genre ? `?genre=${encodeURIComponent(genre)}` : ""));
		}
		return;
	}

	root.dataset.installPlatform = android ? "android" : "ios";
	// O iOS 26 congelou a versão do sistema no user agent; a do Safari
	// ("Version/26.0") continua certa. No 26, Compartilhar foi para o
	// menu •••; no 27, para o menu do ícone de linhas, no campo de endereço.
	// Fora do iPhone (guia aberto no computador), mostra o mais recente.
	const safari = /Version\/(\d+)/.exec(ua);
	const version = Number(safari?.[1]);
	let iosBrowser = "safari27";
	if (ios) {
		if (/(CriOS|FxiOS|EdgiOS|OPT)\//.test(ua) || !safari) iosBrowser = "outro";
		else if (version < 26) iosBrowser = "safari";
		else if (version < 27) iosBrowser = "safari26";
	}
	root.dataset.iosBrowser = iosBrowser;
	if (/FBAN|FBAV|Instagram|BytedanceWebview|musical_ly|TikTok|Twitter|Line\//i.test(ua)) root.classList.add("in-app-browser");

	const refresh = () => {
		const dismissed = Date.now() - Number(store.get(DISMISS_KEY) || 0) < DISMISS_MS;
		root.classList.toggle("show-install", (ios || android) && !dismissed && !store.get(INSTALLED_KEY));
	};
	refresh();

	let deferred = null;
	window.addEventListener("beforeinstallprompt", (event) => {
		event.preventDefault();
		deferred = event;
		root.classList.add("can-install");
		// O evento só vem quando o app não está instalado: se foi removido,
		// o banner pode voltar.
		store.set(INSTALLED_KEY, null);
		refresh();
	});
	window.addEventListener("appinstalled", () => {
		deferred = null;
		root.classList.remove("can-install");
		store.set(INSTALLED_KEY, "1");
		reportInstall();
		refresh();
		document.getElementById("install-modal")?.close();
	});

	const openGuide = () => {
		const dialog = document.getElementById("install-modal");
		if (!dialog || dialog.open) return;
		window.positionModal?.(dialog); // footer-modals.js
		dialog.showModal();
		dialog.querySelector("[data-modal-body]").scrollTop = 0;
	};

	document.addEventListener("click", async (event) => {
		const target = event.target.closest?.("[data-install-action], [data-install-guide], [data-install-dismiss], [data-install-tab], [data-install-copy]");
		if (!target) return;
		const d = target.dataset;
		if ("installDismiss" in d) {
			store.set(DISMISS_KEY, String(Date.now()));
			refresh();
		} else if ("installTab" in d) {
			root.dataset.installPlatform = d.installTab;
		} else if ("installCopy" in d) {
			try {
				await navigator.clipboard.writeText(`${location.origin}/app`);
				target.textContent = "Link copiado!";
			} catch {
				target.textContent = `${location.host}/app`;
			}
		} else if ("installAction" in d && deferred) {
			// O navegador só aceita um prompt() por evento.
			const prompt = deferred;
			deferred = null;
			root.classList.remove("can-install");
			prompt.prompt();
		} else {
			openGuide();
		}
	});
})();
