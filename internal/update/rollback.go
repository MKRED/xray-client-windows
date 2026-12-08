package update

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"
)

// Перед запуском установщика служба пишет pending. Новая служба при старте видит
// его и открывает окно; если запустилась прежняя версия (установщик откатился),
// пишется failed — окно покажет, что обновление не встало.

// Pending — обновление ждёт проверки.
type Pending struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// Failed — обновление не запустилось и откачено.
type Failed struct {
	From   string    `json:"from"`
	To     string    `json:"to"`
	Reason string    `json:"reason"`
	At     time.Time `json:"at"`
}

func pendingPath(dir string) string { return filepath.Join(dir, "update-pending.json") }
func failedPath(dir string) string  { return filepath.Join(dir, "update-failed.json") }

func writeJSON(path string, v any) error {
	raw, _ := json.Marshal(v)
	return os.WriteFile(path, raw, 0o600)
}

func readJSON[T any](path string) *T {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var v T
	if json.Unmarshal(raw, &v) != nil {
		return nil
	}
	return &v
}

func WritePending(dir string, p Pending) error { return writeJSON(pendingPath(dir), p) }
func ReadPending(dir string) *Pending          { return readJSON[Pending](pendingPath(dir)) }
func ClearPending(dir string)                  { os.Remove(pendingPath(dir)) }
func ReadFailed(dir string) *Failed            { return readJSON[Failed](failedPath(dir)) }

// ClearFailed забывает неудачное обновление (вышла версия новее).
func ClearFailed(dir string) { os.Remove(failedPath(dir)) }

// WriteFailed запоминает, что обновление не встало.
func WriteFailed(dir string, f Failed) error { return writeJSON(failedPath(dir), f) }
