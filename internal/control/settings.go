package control

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"github.com/mkred/xray-client-windows/internal/xconf"
)

// Settings — настройки службы, хранятся в settings.json.
type Settings struct {
	Subscription   string          `json:"subscription"`
	Links          []string        `json:"links"`
	SubUpdateHours int             `json:"subUpdateHours"` // 0 — не обновлять автоматически
	Tun            bool            `json:"tun"`
	ProxyPort      int             `json:"proxyPort"`
	Split          xconf.SplitMode `json:"split"`
	Apps           []string        `json:"apps"`
	BlockQuic      bool            `json:"blockQuic"`
	Verbose        bool            `json:"verbose"`
	AutoConnect    bool            `json:"autoConnect"` // подключаться при старте службы
	Selected       string          `json:"selected"`    // ключ выбранного сервера (links.Profile.Key)
}

// Defaults — настройки первого запуска.
func Defaults() Settings {
	return Settings{SubUpdateHours: 6, Tun: true, ProxyPort: 10808, Split: xconf.SplitAll, BlockQuic: true}
}

func (s *Settings) normalize() {
	switch s.Split {
	case xconf.SplitAll, xconf.SplitOnly, xconf.SplitExcept:
	default:
		s.Split = xconf.SplitAll
	}
	if s.ProxyPort <= 0 || s.ProxyPort > 65535 {
		s.ProxyPort = 10808
	}
	if s.SubUpdateHours < 0 {
		s.SubUpdateHours = 0
	}
}

func loadSettings(path string) (Settings, error) {
	s := Defaults()
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	if err := json.Unmarshal(raw, &s); err != nil {
		return Defaults(), err
	}
	s.normalize()
	return s, nil
}

func saveSettings(path string, s Settings) error {
	raw, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// needsRestart — изменились параметры, которые меняют входы ядра (TUN, порт).
// Всё остальное применяется на лету.
func needsRestart(a, b Settings) bool {
	return a.Tun != b.Tun || a.ProxyPort != b.ProxyPort || a.BlockQuic != b.BlockQuic || a.Verbose != b.Verbose
}
