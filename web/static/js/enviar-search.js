// Busca de /enviar: cada página do "carregar mais" é deduplicada no
// servidor, mas a mesma música (título + artista) pode reaparecer numa
// página seguinte vinda de outra coletânea. Depois de cada troca do htmx,
// remove as linhas repetidas de #search-results, mantendo a primeira.
(function () {
  function dedupe() {
    var list = document.getElementById("search-results");
    if (!list) return;
    var seen = {};
    list.querySelectorAll("li[data-song-key]").forEach(function (li) {
      var key = li.getAttribute("data-song-key");
      if (seen[key]) li.remove();
      else seen[key] = true;
    });
  }
  document.addEventListener("htmx:afterSettle", dedupe);
})();
