package control

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"github.com/mkred/xray-client-windows/internal/api"
)

// Settings — тип живёт в api, чтобы окно не тянуло ядро.
type Settings = api.Settings

// Defaults — настройки первого запуска.
func Defaults() Settings { return api.Defaults() }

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
	s.Normalize()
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
