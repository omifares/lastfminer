import { $, status } from "./utils.js";

export function initSpotify() {
  const form = $("#spotify-form");
  if (!form) return;

  const preview = $("#spotify-preview");
  const queueButton = $("#spotify-queue-button");
  const selectAll = $("#spotify-select-all");
  const tbody = $("#spotify-tracks");
  const selectedCount = $("#spotify-selected-count");
  const file = $("#spotify-file");
  const uploadButton = $("#spotify-upload");

  if (
    !preview ||
    !queueButton ||
    !selectAll ||
    !tbody ||
    !selectedCount ||
    !file ||
    !uploadButton
  ) {
    console.error("[Spotify] Elementos obrigatórios ausentes.");
    return;
  }

  let importID = null;
  let results = [];
  const selected = new Set();

  const eligibleTrack = x => x.status === "not_found" && ["pending", "failed"].includes(x.queue_status || "pending");
  function update() {
    const eligible = results.filter((x) => eligibleTrack(x)).length;

    selectedCount.textContent = `${selected.size} selecionadas`;

    queueButton.disabled = !importID || selected.size === 0;

    selectAll.checked = eligible > 0 && selected.size === eligible;

    selectAll.indeterminate = selected.size > 0 && selected.size < eligible;

    document.querySelectorAll("[data-spotify-index]").forEach((c) => {
      c.checked = selected.has(Number(c.dataset.spotifyIndex));
    });
  }

  function processingCell(result) {
    const td = document.createElement("td");
    const state = result.queue_status || "pending";
    td.className = "spotify-status queue-" + state;
    td.textContent = ({pending:"Pendente",queued:"Na fila",downloading:"Baixando",completed:"Concluído",skipped_existing:"Já existente",failed:"Falhou"})[state] || state;
    td.title = result.queue_error || "";
    return td;
  }
  function render(data) {
    tbody.replaceChildren();

    $("#spotify-filename").textContent =
      data.original_filename || "Arquivo CSV";

    $("#spotify-total").textContent = data.imported ?? 0;
    $("#spotify-skipped").textContent = data.skipped ?? 0;
    $("#spotify-duplicates").textContent = data.duplicates ?? 0;
    $("#spotify-rows").textContent = data.rows_read ?? 0;

    $("#spotify-playlist-title").textContent =
      data.playlist_name || "Conteúdo do arquivo";

    importID = data.id || null;

    results = Array.isArray(data.results)
      ? data.results
      : (data.tracks || []).map((track) => ({
          track,
          status: "unchecked",
          matches: [],
        }));

    selected.clear();

    const counts = {
      exists: 0,
      not_found: 0,
      ambiguous: 0,
      unchecked: 0,
    };

    results.forEach((x) => {
      const s = x.status || "unchecked";
      counts[s] === undefined ? counts.unchecked++ : counts[s]++;
    });

    const summary = $("#spotify-match-summary");
    summary.replaceChildren();

    [
      ["Já na biblioteca", counts.exists],
      ["Não encontradas", counts.not_found],
      ["Ambíguas", counts.ambiguous],
      ["Não analisadas", counts.unchecked],
    ].forEach(([name, n]) => {
      const card = document.createElement("div");
      card.className = "summary-item";

      const strong = document.createElement("strong");
      strong.textContent = n;

      const span = document.createElement("span");
      span.textContent = name;

      card.append(strong, span);
      summary.append(card);
    });

    const labels = {
      exists: "Já existe",
      not_found: "Não encontrada",
      ambiguous: "Ambígua",
      unchecked: "Não analisada",
    };

    results.slice(0, 100).forEach((result, index) => {
      const t = result.track || result;
      const row = document.createElement("tr");
      const selection = document.createElement("td");
      const s = result.status || "unchecked";

      if (eligibleTrack(result) && importID) {
        const checkbox = document.createElement("input");
        checkbox.type = "checkbox";
        checkbox.dataset.spotifyIndex = index;

        checkbox.addEventListener("change", () => {
          checkbox.checked ? selected.add(index) : selected.delete(index);

          update();
        });

        selection.append(checkbox);
      } else {
        selection.textContent = "—";
      }

      const cell = (value) => {
        const td = document.createElement("td");
        td.textContent = value || "";
        return td;
      };

      const statusCell = cell(labels[s] || "Desconhecido");
      statusCell.className = "spotify-status " + s;

      const library = cell("—");
      const matches = Array.isArray(result.matches) ? result.matches : [];

      if (matches.length === 1) {
        library.textContent = matches[0].path || "";
        library.title = matches[0].path || "";
      } else if (matches.length > 1) {
        library.textContent = `${matches.length} possíveis correspondências`;

        library.title = matches
          .map((x) => x.path)
          .filter(Boolean)
          .join("\n");
      }

      row.append(
        selection,
        cell(index + 1),
        cell(t.title),
        cell(t.artist),
        cell(t.album),
        statusCell,
        library,
        processingCell(result),
      );

      tbody.append(row);
    });

    $("#spotify-preview-count").textContent =
      `Exibindo ${Math.min(results.length, 100)} de ${results.length} faixas.`;

    preview.classList.remove("hidden");
    update();
  }

  selectAll.addEventListener("change", () => {
    if (selectAll.checked) {
      results.forEach((x, i) => {
        if (eligibleTrack(x)) selected.add(i);
      });
    } else {
      selected.clear();
    }

    update();
  });

  queueButton.addEventListener("click", async () => {
    if (!importID || !selected.size) return;

    queueButton.disabled = true;
    status($("#spotify-queue-status"), "Adicionando faixas à fila…");

    try {
      const response = await fetch("/spotify/queue", {
        method: "POST",
        headers: {
          "Content-Type": "application/json",
        },
        body: JSON.stringify({
          import_id: importID,
          indexes: [...selected],
        }),
      });

      const raw = await response.text();
      let data;

      try {
        data = JSON.parse(raw);
      } catch {
        throw Error(raw || "Falha ao adicionar faixas.");
      }

      if (!response.ok) {
        throw Error(data.error || raw || "Falha ao adicionar faixas.");
      }

      const refreshed = await fetch(`/spotify/imports/${importID}`);
      if (refreshed.ok) render(await refreshed.json());
      (data.processed_indexes || []).forEach((i) => {
        selected.delete(i);
      });

      status(
        $("#spotify-queue-status"),
        `${data.accepted} adicionadas à fila. ${data.rejected} recusadas ou não processadas.`,
        data.rejected > 0,
      );
    } catch (error) {
      status($("#spotify-queue-status"), error.message, true);
    } finally {
      update();
    }
  });

  form.addEventListener("submit", async (event) => {
    event.preventDefault();

    if (!file.files.length) {
      status($("#spotify-status"), "Selecione um arquivo CSV.", true);
      return;
    }

    uploadButton.disabled = true;
    status($("#spotify-status"), "Analisando arquivo…");
    preview.classList.add("hidden");

    try {
      const response = await fetch("/spotify/import", {
        method: "POST",
        body: new FormData(form),
      });

      const raw = await response.text();
      let data;

      try {
        data = JSON.parse(raw);
      } catch {
        throw Error(raw || "Resposta inválida do servidor.");
      }

      if (!response.ok) {
        throw Error(data.error || "Não foi possível analisar o CSV.");
      }

      render(data);

      status(
        $("#spotify-status"),
        "Arquivo analisado com sucesso. Nenhuma faixa foi baixada.",
      );
    } catch (error) {
      status($("#spotify-status"), error.message, true);
    } finally {
      uploadButton.disabled = false;
    }
  });

  async function restoreImport() {
    try {
      const response = await fetch("/spotify/imports/latest");

      if (response.status === 204) return;

      if (!response.ok) {
        throw new Error("Não foi possível recuperar a importação.");
      }

      const data = await response.json();

      render(data);

      status(
        $("#spotify-status"),
        `Importação recuperada: ${data.original_filename}`,
      );
    } catch (error) {
      console.error("[Spotify] Erro ao recuperar importação:", error);
    }
  }

  update();
  restoreImport();
}
