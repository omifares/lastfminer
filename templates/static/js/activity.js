import { $ } from "./utils.js";

export function initActivity() {
  const area = $("#activity");

  if (!area) return;

  $("#clear-activity")?.addEventListener("click", () => area.replaceChildren());

  const events = new EventSource("/events");

  events.onmessage = (e) => {
    const wrapper = document.createElement("div");
    wrapper.innerHTML = e.data;
    area.append(...wrapper.childNodes);

    while (area.children.length > 300) area.firstElementChild?.remove();
    area.scrollTop = area.scrollHeight;
  };

  events.onerror = (e) =>
    console.warn("EventSource desconectado; tentando reconectar.", e);
}
