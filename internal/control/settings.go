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

// needsRestart — изменились входы ядра (TUN, порт, QUIC). Сначала они меняются на ходу
// (applyInputsLocked), перезапуск — только если так не вышло. Подробный лог ядро
// спрашивает у службы само (logx), ему перезапуск не нужен.
func needsRestart(a, b Settings) bool {
	ap, au, apw := a.LocalProxy()
	bp, bu, bpw := b.LocalProxy()
	return a.Tun != b.Tun || ap != bp || au != bu || apw != bpw || a.BlockQuic != b.BlockQuic
}
