import { $, $$, status, postForm } from "./utils.js";
export function initMixes() {
  const form = $("#mix-form");
  if (!form) return;
  function sourceFields() {
    $("#manual-field").classList.toggle(
      "hidden",
      $("#mix-source").value !== "manual",
    );
  }
  function reset() {
    form.reset();
    $("#mix-id").value = "";
    $("#editor-title").textContent = "Novo mix";
    $("#mix-tracks").value = 15;
    $("#mix-enabled").checked = true;
    sourceFields();
  }
  document.addEventListener("mix:new", reset);
  $("#mix-source").addEventListener("change", sourceFields);
  form.addEventListener("submit", async (e) => {
    e.preventDefault();
    if (await postForm(form, $("#mix-form-status"), "Mix salvo."))
      location.href = "/";
  });
  $$("[data-edit]").forEach((button) =>
    button.addEventListener("click", () => {
      const d = button.closest(".mix-row")?.querySelector(".mix-data")?.dataset;
      if (!d) return;
      for (const [id, key] of [
        ["mix-id", "id"],
        ["mix-name", "name"],
        ["mix-source", "source"],
        ["mix-genre", "genre"],
        ["mix-artists", "artists"],
        ["mix-exclude", "exclude"],
        ["mix-tracks", "tracks"],
        ["mix-schedule", "schedule"],
        ["mix-update", "update"],
        ["mix-manual", "manual"],
      ])
        $("#" + id).value = d[key] || "";
      $("#mix-enabled").checked = d.enabled === "true";
      $("#mix-preserve").checked = d.preserve === "true";
      $("#editor-title").textContent = "Editar mix";
      sourceFields();
      // Navega sem disparar o reset de novo.
      $$(".page").forEach((e) =>
        e.classList.toggle("active", e.id === "page-editor"),
      );
      $$("[data-page]").forEach((e) =>
        e.classList.toggle("active", e.dataset.page === "editor"),
      );
      $("#top-title").textContent = "Criar / editar mix";
    }),
  );
  $$("[data-run]").forEach((b) =>
    b.addEventListener("click", async () => {
      b.disabled = true;
      try {
        const r = await fetch("/mix/run", {
          method: "POST",
          body: new URLSearchParams({ id: b.dataset.run }),
        });
        status($("#mix-status"), await r.text(), !r.ok);
      } catch {
        status($("#mix-status"), "Falha ao executar mix.", true);
      } finally {
        b.disabled = false;
      }
    }),
  );
  $$("[data-delete]").forEach((f) =>
    f.addEventListener("submit", async (e) => {
      e.preventDefault();
      if (!confirm("Excluir este mix?")) return;
      try {
        const r = await fetch(f.action, {
          method: "POST",
          body: new FormData(f),
        });
        if (r.ok) location.reload();
        else status($("#mix-status"), await r.text(), true);
      } catch {
        status($("#mix-status"), "Falha ao excluir mix.", true);
      }
    }),
  );
  sourceFields();
}
