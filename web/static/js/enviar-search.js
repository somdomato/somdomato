// Busca de /enviar: cada página do "carregar mais" é deduplicada no
// servidor, mas a mesma música (título + artista) pode reaparecer numa
// página seguinte vinda de outra coletânea. Depois de cada troca do htmx,
// remove as linhas repetidas de cada lista de resultados (a da página
// /enviar e a do modal — ambas marcadas com data-enviar-results), mantendo
// a primeira.
(function () {
  function dedupe() {
    document.querySelectorAll("[data-enviar-results]").forEach(function (list) {
      var seen = {};
      list.querySelectorAll("li[data-song-key]").forEach(function (li) {
        var key = li.getAttribute("data-song-key");
        if (seen[key]) li.remove();
        else seen[key] = true;
      });
    });
  }
  document.addEventListener("htmx:afterSettle", dedupe);
})();
