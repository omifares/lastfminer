import { $, $$, status, postForm } from "./utils.js";
export function initLastFM() {
  const f = $("#settings-form");
  f?.addEventListener("submit", async (e) => {
    e.preventDefault();
    await postForm(f, $("#settings-status"), "Configuração salva.");
  });
  function bindRecs() {
    $$("[data-download-track]").forEach((b) =>
      b.addEventListener("click", async () => {
        b.disabled = true;
        try {
          const r = await fetch("/download", {
            method: "POST",
            body: new URLSearchParams({
              artist: b.dataset.artist,
              track: b.dataset.track,
            }),
          });
          status($("#recs-status"), await r.text(), !r.ok);
        } catch {
          status($("#recs-status"), "Falha ao adicionar faixa.", true);
        } finally {
          b.disabled = false;
        }
      }),
    );
  }
  $("#sync")?.addEventListener("click", async (e) => {
    const b = e.currentTarget;
    b.disabled = true;
    status($("#recs-status"), "Sincronizando…");
    try {
      const r = await fetch("/sync");
      const t = await r.text();
      if (!r.ok) throw Error(t.replace(/<[^>]*>/g, " ").trim());
      if (!t.trim()) throw Error("O servidor retornou uma lista vazia sem conteúdo.");
      $("#recs").innerHTML = t;
      status($("#recs-status"), "Sincronização concluída.");
      bindRecs();
    } catch (err) {
      status($("#recs-status"), err.message, true);
    } finally {
      b.disabled = false;
    }
  });
  $("#download-all")?.addEventListener("click", async () => {
    try {
      const r = await fetch("/download-all", { method: "POST" });
      status($("#recs-status"), await r.text(), !r.ok);
    } catch {
      status($("#recs-status"), "Falha ao adicionar recomendações.", true);
    }
  });
}
