package mixes

import (
	"fmt"
	"strings"
	"sync"
	"time"
)

const (
	UpdateReplace = "replace"
	UpdateAppend  = "append"
)

type Engine struct {
	mu    sync.RWMutex
	path  string
	state State
}

func NewEngine(path string) (*Engine, error) {
	if strings.TrimSpace(path) == "" {
		path = DefaultStatePath
	}

	state, err := LoadState(path)
	if err != nil {
		return nil, err
	}

	return &Engine{
		path:  path,
		state: state,
	}, nil
}

func (e *Engine) Update(mix Mix, discovered []Track) error {
	if strings.TrimSpace(mix.ID) == "" {
		return fmt.Errorf("o mix precisa de um ID")
	}

	if mix.UpdateMode != UpdateReplace && mix.UpdateMode != UpdateAppend {
		return fmt.Errorf("modo de atualização inválido: %q", mix.UpdateMode)
	}

	e.mu.Lock()
	defer e.mu.Unlock()

	next := cloneState(e.state)

	old := next.Mixes[mix.ID]
	newTracks := deduplicate(discovered)

	// Evita limpar o mix caso não haja newTracks
	if mix.UpdateMode == UpdateReplace && len(newTracks) == 0 {
		return fmt.Errorf(
			"descoberta vazia para o mix %q; composição anterior preservada",
			mix.ID,
		)
	}

	switch mix.UpdateMode {
	case UpdateReplace:
		old.Tracks = newTracks

	case UpdateAppend:
		old.Tracks = deduplicate(append(old.Tracks, newTracks...))
	}

	old.Preserve = mix.Preserve
	old.UpdateMode = mix.UpdateMode
	old.LastUpdate = time.Now().UTC()

	next.Mixes[mix.ID] = old

	if err := SaveState(e.path, next); err != nil {
		return err
	}

	e.state = next
	return nil
}

func (e *Engine) Get(mixID string) (MixState, bool) {
	e.mu.RLock()
	defer e.mu.RUnlock()

	state, ok := e.state.Mixes[mixID]
	if !ok {
		return MixState{}, false
	}

	state.Tracks = append([]Track(nil), state.Tracks...)
	return state, true
}

func (e *Engine) Snapshot() State {
	e.mu.RLock()
	defer e.mu.RUnlock()

	return cloneState(e.state)
}

func deduplicate(tracks []Track) []Track {
	result := make([]Track, 0, len(tracks))
	seen := make(map[string]bool)

	for _, track := range tracks {
		track.Artist = strings.TrimSpace(track.Artist)
		track.Title = strings.TrimSpace(track.Title)

		if track.Artist == "" || track.Title == "" {
			continue
		}

		key := strings.ToLower(track.Artist) + "\x00" +
			strings.ToLower(track.Title)

		if seen[key] {
			continue
		}

		seen[key] = true
		result = append(result, track)
	}

	return result
}

func cloneState(src State) State {
	dst := State{
		Mixes: make(map[string]MixState, len(src.Mixes)),
	}

	for id, mixState := range src.Mixes {
		mixState.Tracks = append([]Track(nil), mixState.Tracks...)
		dst.Mixes[id] = mixState
	}

	return dst
}
