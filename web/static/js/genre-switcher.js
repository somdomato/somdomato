// Menu customizado de troca de rádio (GenreSwitcher em player.templ).
//
// O menu é só a "cara" de um <select data-genre-select> oculto: ao escolher
// uma rádio, mudamos o valor do <select> e disparamos "change" nele — o
// hx-get do próprio <select> e o listener delegado de player.js seguem
// fazendo todo o trabalho de troca, exatamente como com o <select> nativo.
//
// Listeners delegados em document e instalados uma única vez: o header tem
// hx-preserve e este script é reexecutado a cada navegação via hx-boost.
if (!window.sdmGenreSwitcherListeners) {
	window.sdmGenreSwitcherListeners = true;

	const parts = (root) => ({
		select: root.querySelector("[data-genre-select]"),
		trigger: root.querySelector("[data-genre-trigger]"),
		menu: root.querySelector("[data-genre-menu]"),
		current: root.querySelector("[data-genre-current]"),
		options: [...root.querySelectorAll("[data-genre-option]")],
	});

	const isOpen = (root) => parts(root).menu?.classList.contains("is-open");

	const setActive = (root, option) => {
		const { menu, options } = parts(root);
		options.forEach((o) => o.classList.toggle("is-active", o === option));
		if (option) {
			menu.setAttribute("aria-activedescendant", option.id);
			option.scrollIntoView({ block: "nearest" });
		} else {
			menu.removeAttribute("aria-activedescendant");
		}
	};

	// Reflete no menu o valor atual do <select> (também usado após
	// voltar/avançar no histórico, quando o <select> muda sem o menu).
	const sync = (root) => {
		const { select, trigger, current, options } = parts(root);
		if (!select) return;
		const value = select.value;
		let label = "";
		options.forEach((o) => {
			const selected = o.dataset.value === value;
			o.setAttribute("aria-selected", selected ? "true" : "false");
			if (selected) label = o.dataset.label;
		});
		if (current && label) current.textContent = label;
		if (trigger && label) trigger.setAttribute("aria-label", `Rádio: ${label}. Trocar rádio`);
	};

	const open = (root) => {
		const { trigger, menu, options } = parts(root);
		if (!menu) return;
		document.querySelectorAll("[data-genre-switcher]").forEach((r) => r !== root && close(r));
		sync(root);
		menu.classList.add("is-open");
		trigger.setAttribute("aria-expanded", "true");
		setActive(root, options.find((o) => o.getAttribute("aria-selected") === "true") || options[0]);
		menu.focus({ preventScroll: true });
	};

	const close = (root, { focusTrigger = false } = {}) => {
		const { trigger, menu } = parts(root);
		if (!menu?.classList.contains("is-open")) return;
		menu.classList.remove("is-open");
		trigger.setAttribute("aria-expanded", "false");
		setActive(root, null);
		if (focusTrigger) trigger.focus({ preventScroll: true });
	};

	const choose = (root, option) => {
		const { select } = parts(root);
		close(root, { focusTrigger: true });
		if (!select || !option || select.value === option.dataset.value) return;
		select.value = option.dataset.value;
		sync(root);
		select.dispatchEvent(new Event("change", { bubbles: true }));
	};

	document.addEventListener("click", (event) => {
		const trigger = event.target.closest?.("[data-genre-trigger]");
		if (trigger) {
			const root = trigger.closest("[data-genre-switcher]");
			isOpen(root) ? close(root) : open(root);
			return;
		}

		const option = event.target.closest?.("[data-genre-option]");
		if (option) {
			choose(option.closest("[data-genre-switcher]"), option);
			return;
		}

		// Clique fora fecha qualquer menu aberto.
		document.querySelectorAll("[data-genre-switcher]").forEach((root) => {
			if (!root.contains(event.target)) close(root);
		});
	});

	document.addEventListener("mousemove", (event) => {
		const option = event.target.closest?.("[data-genre-option]");
		if (!option || option.classList.contains("is-active")) return;
		const root = option.closest("[data-genre-switcher]");
		const { options } = parts(root);
		options.forEach((o) => o.classList.toggle("is-active", o === option));
		parts(root).menu.setAttribute("aria-activedescendant", option.id);
	});

	document.addEventListener("keydown", (event) => {
		const trigger = event.target.closest?.("[data-genre-trigger]");
		if (trigger && ["ArrowDown", "ArrowUp"].includes(event.key)) {
			event.preventDefault();
			open(trigger.closest("[data-genre-switcher]"));
			return;
		}

		const menu = event.target.closest?.("[data-genre-menu]");
		if (!menu) return;
		const root = menu.closest("[data-genre-switcher]");
		const { options } = parts(root);
		const index = options.findIndex((o) => o.classList.contains("is-active"));

		switch (event.key) {
			case "ArrowDown":
				event.preventDefault();
				setActive(root, options[(index + 1) % options.length]);
				break;
			case "ArrowUp":
				event.preventDefault();
				setActive(root, options[(index - 1 + options.length) % options.length]);
				break;
			case "Home":
				event.preventDefault();
				setActive(root, options[0]);
				break;
			case "End":
				event.preventDefault();
				setActive(root, options[options.length - 1]);
				break;
			case "Enter":
			case " ":
				event.preventDefault();
				choose(root, options[index]);
				break;
			case "Escape":
				event.preventDefault();
				close(root, { focusTrigger: true });
				break;
			case "Tab":
				close(root);
				break;
			default: {
				// Busca pela primeira letra (ex.: "m" → Modão).
				if (event.key.length !== 1) return;
				const key = event.key.toLocaleLowerCase("pt-BR");
				const normalize = (s) => s.normalize("NFD").replace(/\p{Diacritic}/gu, "").toLocaleLowerCase("pt-BR");
				const ordered = [...options.slice(index + 1), ...options.slice(0, index + 1)];
				const match = ordered.find((o) => normalize(o.dataset.label).startsWith(normalize(key)));
				if (match) setActive(root, match);
			}
		}
	});

	// Fecha ao perder o foco para fora do componente (ex.: Tab, clique em
	// outra janela).
	document.addEventListener("focusout", (event) => {
		const root = event.target.closest?.("[data-genre-switcher]");
		if (!root) return;
		requestAnimationFrame(() => {
			if (!root.contains(document.activeElement)) close(root);
		});
	});

	// Voltar/avançar no histórico restaura a página com outro ?genre=; o
	// <select> é a fonte da verdade, então só refletimos no menu.
	document.addEventListener("change", (event) => {
		const select = event.target.closest?.("[data-genre-select]");
		if (select) sync(select.closest("[data-genre-switcher]"));
	});
}
