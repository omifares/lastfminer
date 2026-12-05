export const $ = (s, r = document) => r.querySelector(s);
export const $$ = (s, r = document) => [...r.querySelectorAll(s)];
export function status(el, message, error = false) {
  if (typeof el === "string") el = $(el);
  if (!el) {
    console.warn("Elemento não encontrado:", el);
    return;
  }
  el.textContent = message;
  el.classList.toggle("error", error);
}
export async function postForm(form, target, success) {
  status(target, "Enviando…");
  try {
    const r = await fetch(form.action, {
      method: "POST",
      body: new FormData(form),
    });
    const t = await r.text();
    if (!r.ok) throw Error(t || "Pedido falhou.");
    status(target, success || t);
    return true;
  } catch (e) {
    status(target, e.message, true);
    return false;
  }
}
