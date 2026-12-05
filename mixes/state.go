package mixes

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

const DefaultStatePath = "/app/data/state.json"

type MixState struct {
	Tracks     []Track   `json:"tracks"`
	Preserve   bool      `json:"preserve"`
	UpdateMode string    `json:"update_mode"`
	LastUpdate time.Time `json:"last_update"`
}

type State struct {
	Mixes map[string]MixState `json:"mixes"`
}

func LoadState(path string) (State, error) {
	state := State{
		Mixes: make(map[string]MixState),
	}

	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return state, nil
		}
		return state, fmt.Errorf("ler estado dos mixes: %w", err)
	}

	if err := json.Unmarshal(data, &state); err != nil {
		return State{}, fmt.Errorf("interpretar estado dos mixes: %w", err)
	}

	if state.Mixes == nil {
		state.Mixes = make(map[string]MixState)
	}

	return state, nil
}

func SaveState(path string, state State) error {
	if state.Mixes == nil {
		state.Mixes = make(map[string]MixState)
	}

	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return fmt.Errorf("serializar estado dos mixes: %w", err)
	}

	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return fmt.Errorf("criar diretório do estado: %w", err)
	}

	tmp, err := os.CreateTemp(dir, "state-*.tmp")
	if err != nil {
		return fmt.Errorf("criar ficheiro temporário: %w", err)
	}

	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)

	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}

	if err := os.Rename(tmpPath, path); err != nil {
		return fmt.Errorf("guardar estado dos mixes: %w", err)
	}

	return nil
}
