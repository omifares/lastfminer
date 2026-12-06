import { $, $$ } from "./utils.js";

export function initNavigation() {
  const shell = $("#shell");

  if (!shell) return;

  const titles = {
    mixes: "Mixes",
    editor: "Criar / editar mix",
    search: "Adicionar faixa",
    spotify: "Importar Spotify",
    recommendations: "Recomendações Last.fm",
    lastfm: "Configuração Last.fm",
    activity: "Atividade",
  };

  function page(name) {
    if (!$("#page-" + name)) return;
    $$(".page").forEach((e) =>
      e.classList.toggle("active", e.id === "page-" + name),
    );

    $$("[data-page]").forEach((e) =>
      { const active = e.dataset.page === name; e.classList.toggle("active", active); if (active) e.setAttribute("aria-current", "page"); else e.removeAttribute("aria-current"); },
    );

    if ($("#top-title")) $("#top-title").textContent = titles[name] || name;

    shell.classList.remove("mobile-open");
    $("#toggle")?.setAttribute("aria-expanded", "false");

    if (name === "editor" && $("#mix-id") && !$("#mix-id").value)
      document.dispatchEvent(new Event("mix:new"));
  }

  $$("[data-page]").forEach((b) =>
    b.addEventListener("click", () => page(b.dataset.page)),
  );

  $$("[data-go]").forEach((b) =>
    b.addEventListener("click", () => page(b.dataset.go)),
  );

  $("#toggle")?.addEventListener("click", () => {
    if (matchMedia("(max-width:720px)").matches)
      shell.classList.toggle("mobile-open");
    else shell.classList.toggle("collapsed");
    $("#toggle")?.setAttribute("aria-expanded", String(shell.classList.contains("mobile-open")));
  });

  $("#overlay")?.addEventListener("click", () => { shell.classList.remove("mobile-open"); $("#toggle")?.setAttribute("aria-expanded", "false"); },
  );
}
