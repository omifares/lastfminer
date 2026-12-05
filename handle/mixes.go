package handle

import (
	"fmt"
	"html"
	"log"
	"net/http"
	"strconv"
	"strings"

	"github.com/omifares/lastfminer/config"
	"github.com/omifares/lastfminer/services"
)

func (h *Handler) HandleSaveMix(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Método não permitido", http.StatusMethodNotAllowed)
		return
	}

	name := strings.TrimSpace(r.FormValue("name"))
	source := strings.TrimSpace(r.FormValue("source"))
	if name == "" {
		http.Error(w, "O nome do mix é obrigatório.", http.StatusBadRequest)
		return
	}

	tracksLimit, err := strconv.Atoi(r.FormValue("tracks"))
	if err != nil || tracksLimit < 1 {
		http.Error(w, "A quantidade de faixas deve ser pelo menos 1.", http.StatusBadRequest)
		return
	}

	manualTracks, err := services.ParseManualTracks(r.FormValue("manual_tracks"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	updateMode := strings.TrimSpace(r.FormValue("update_mode"))
	if updateMode == "" {
		updateMode = config.UpdateAppend
	}

	mix := config.Mix{
		ID:           strings.TrimSpace(r.FormValue("id")),
		Name:         name,
		Enabled:      r.FormValue("enabled") == "true" || r.FormValue("enabled") == "on",
		Preserve:     r.FormValue("preserve") == "true" || r.FormValue("preserve") == "on",
		Source:       source,
		Genre:        strings.TrimSpace(r.FormValue("genre")),
		Artists:      services.SplitValues(r.FormValue("artists")),
		Exclude:      services.SplitValues(r.FormValue("exclude")),
		ManualTracks: manualTracks,
		Tracks:       tracksLimit,
		Schedule:     strings.TrimSpace(r.FormValue("schedule")),
		UpdateMode:   updateMode,
	}

	if mix.Schedule == "" {
		mix.Schedule = "manual"
	}

	err = h.UpdateConfig(func(next *config.Config) error {
		if mix.ID == "" {
			mix.ID = services.NewMixID(name, next.Mixes)
		}

		for i := range next.Mixes {
			if next.Mixes[i].ID == mix.ID {
				next.Mixes[i] = mix
				return nil
			}
		}

		next.Mixes = append(next.Mixes, mix)
		return nil
	})
	if err != nil {
		log.Printf("[MIX] Erro ao guardar mix: %v", err)
		http.Error(
			w,
			"Não foi possível guardar o mix: "+err.Error(),
			http.StatusInternalServerError,
		)
		return
	}

	log.Printf("[MIX] Mix %q guardado (ID: %s)", mix.Name, mix.ID)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (h *Handler) HandleDeleteMix(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Método não permitido", http.StatusMethodNotAllowed)
		return
	}

	id := strings.TrimSpace(r.FormValue("id"))
	if id == "" {
		http.Error(w, "ID do mix obrigatório.", http.StatusBadRequest)
		return
	}

	err := h.UpdateConfig(func(next *config.Config) error {
		mixes := make([]config.Mix, 0, len(next.Mixes))

		found := false
		for _, mix := range next.Mixes {
			if mix.ID == id {
				found = true
				continue
			}
			mixes = append(mixes, mix)
		}

		if !found {
			return fmt.Errorf("mix não encontrado")
		}

		next.Mixes = mixes
		return nil
	})
	if err != nil {
		if err.Error() == "mix não encontrado" {
			http.Error(w, err.Error()+".", http.StatusNotFound)
			return
		}
		http.Error(w, "Não foi possível guardar a configuração.", http.StatusInternalServerError)
		return
	}

	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (h *Handler) HandleRunMix(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Método não permitido", http.StatusMethodNotAllowed)
		return
	}

	id := strings.TrimSpace(r.FormValue("id"))
	cfg := h.GetConfig()

	var selected *config.Mix
	for i := range cfg.Mixes {
		if cfg.Mixes[i].ID == id {
			mixCopy := cfg.Mixes[i]
			selected = &mixCopy
			break
		}
	}

	if selected == nil {
		http.Error(w, "Mix não encontrado.", http.StatusNotFound)
		return
	}

	discovered, added, err := h.ExecuteMix(r.Context(), cfg, *selected)
	if err != nil {
		log.Printf("[MIX] Erro ao executar %q: %v", selected.Name, err)
		http.Error(
			w,
			"Erro ao executar o mix: "+err.Error(),
			http.StatusBadRequest,
		)
		return
	}

	fmt.Fprintf(
		w,
		"Mix %s: %d faixas descobertas; %d adicionadas à fila.",
		html.EscapeString(selected.Name),
		discovered,
		added,
	)
}
