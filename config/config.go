package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	SourceLastFM  = "lastfm"
	SourceLibrary = "library"
	SourceManual  = "manual"

	UpdateReplace = "replace"
	UpdateAppend  = "append"
)

type Track struct {
	Artist string `json:"artist"`
	Title  string `json:"title"`
}

type Mix struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Enabled      bool     `json:"enabled"`
	Source       string   `json:"source"`
	Genre        string   `json:"genre,omitempty"`
	Artists      []string `json:"artists,omitempty"`
	Exclude      []string `json:"exclude,omitempty"`
	ManualTracks []Track  `json:"manual_tracks,omitempty"`
	Tracks       int      `json:"tracks"`
	Schedule     string   `json:"schedule"`
	UpdateMode   string   `json:"update_mode"`
	Preserve     bool     `json:"preserve"`
}

type Config struct {
	Username       string `json:"username"`
	Limit          int    `json:"limit"`
	ExpungeEnabled bool   `json:"expunge_enabled"`
	Mixes          []Mix  `json:"mixes"`
}

const configPath = "/app/data/config.json"

func LoadConfig() (Config, error) {
	var c Config

	data, err := os.ReadFile(configPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			c.Limit = 10
			return c, nil
		}
		return c, err
	}

	if err := json.Unmarshal(data, &c); err != nil {
		return c, fmt.Errorf("ler configuração: %w", err)
	}

	if c.Limit <= 0 {
		c.Limit = 10
	}

	// Compatibilidade com configurações anteriores.
	for i := range c.Mixes {
		if c.Mixes[i].UpdateMode == "" {
			c.Mixes[i].UpdateMode = UpdateAppend
		}
	}

	if err := c.Validate(); err != nil {
		return c, err
	}

	return c, nil
}

func SaveConfig(c Config) error {
	if c.Limit <= 0 {
		c.Limit = 10
	}

	if err := c.Validate(); err != nil {
		return err
	}

	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return fmt.Errorf("serializar configuração: %w", err)
	}

	dir := filepath.Dir(configPath)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return fmt.Errorf("criar diretório da configuração: %w", err)
	}

	tmp, err := os.CreateTemp(dir, "config-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()

	defer os.Remove(tmpName)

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

	if err := os.Rename(tmpName, configPath); err != nil {
		return fmt.Errorf("substituir configuração: %w", err)
	}

	return nil
}

func (c Config) Validate() error {
	ids := make(map[string]bool)

	for _, m := range c.Mixes {
		if strings.TrimSpace(m.ID) == "" {
			return fmt.Errorf("cada mix precisa de um ID")
		}
		if ids[m.ID] {
			return fmt.Errorf("ID de mix duplicado: %q", m.ID)
		}
		ids[m.ID] = true

		switch m.Source {
		case SourceLastFM, SourceLibrary, SourceManual:
		default:
			return fmt.Errorf("fonte inválida no mix %q: %q", m.ID, m.Source)
		}

		switch m.UpdateMode {
		case UpdateReplace, UpdateAppend:
		default:
			return fmt.Errorf(
				"update_mode inválido no mix %q: %q",
				m.ID, m.UpdateMode,
			)
		}

		if m.Tracks < 0 {
			return fmt.Errorf("tracks não pode ser negativo no mix %q", m.ID)
		}

		if m.Source == SourceManual {
			for _, t := range m.ManualTracks {
				if strings.TrimSpace(t.Artist) == "" ||
					strings.TrimSpace(t.Title) == "" {
					return fmt.Errorf(
						"faixa manual incompleta no mix %q", m.ID,
					)
				}
			}
		}
	}

	return nil
}
