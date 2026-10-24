package mixes

type Mix struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Enabled bool   `json:"enabled"`

	Source  string   `json:"source"`
	Genre   string   `json:"genre,omitempty"`
	Artists []string `json:"artists,omitempty"`
	Tracks  int      `json:"tracks"`

	Schedule   string `json:"schedule"`
	UpdateMode string `json:"update_mode"` // replace ou append
	Preserve   bool   `json:"preserve"`
}
