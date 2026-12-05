import { $, postForm } from "./utils.js";

export function initDownloads() {
  const f = $("#download-form");

  if (!f) return;

  f.addEventListener("submit", async (e) => {
    e.preventDefault();
    if (await postForm(f, $("#download-status"), "Faixa adicionada à fila."))
      f.reset();
  });
}
