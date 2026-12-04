// Botão "limpar busca" dos painéis de Pedidos e Enviar (ver
// searchClearButton em templates/components/panels.templ). Delegado no
// document porque os painéis dos modais chegam depois via htmx.
(function () {
  document.addEventListener("click", function (e) {
    var btn = e.target.closest("[data-search-clear]");
    if (!btn) return;
    var input = btn.parentElement.querySelector('input[type="search"]');
    if (!input) return;
    input.value = "";
    input.focus();
    // "search" está no hx-trigger dos formulários: dispara a busca vazia,
    // que o servidor responde sem resultados, esvaziando a lista.
    input.dispatchEvent(new Event("search", { bubbles: true }));
  });

  // Esc com texto no campo limpa a busca sem fechar o modal.
  document.addEventListener("keydown", function (e) {
    if (e.key !== "Escape") return;
    var input = e.target;
    if (!input.matches || !input.matches('input[type="search"]') || !input.value) return;
    var btn = input.parentElement.querySelector("[data-search-clear]");
    if (!btn) return;
    e.preventDefault();
    e.stopPropagation();
    btn.click();
  }, true);
})();
