package update

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Откат: служба перед перезапуском пишет pending, новая версия (процесс «xray-svc restart»)
// ждёт, пока новая служба ответит своей версией. Не ответила за отведённое время —
// старые файлы (*.old) возвращаются, служба запускается снова, в failed — причина.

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

// Rollback возвращает файлы из *.old, новые становятся *.failed. Работающий exe Windows
// даёт переименовать, поэтому откат может делать сам новый xray-svc.exe.
func Rollback(target string) error {
	old, _ := filepath.Glob(filepath.Join(target, "*.old"))
	if len(old) == 0 {
		return errors.New("нет старых файлов для отката")
	}
	var errs []error
	for _, o := range old {
		cur := strings.TrimSuffix(o, ".old")
		if _, err := os.Stat(cur); err == nil {
			os.Remove(cur + ".failed")
			if err := os.Rename(cur, cur+".failed"); err != nil {
				errs = append(errs, err)
				continue
			}
		}
		if err := os.Rename(o, cur); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// Finish проверяет обновление после перезапуска службы. version спрашивает у службы
// её версию; если за wait она не ответила версией p.To, файлы откатываются: stop,
// Rollback, start. Возвращает причину отката или nil, если всё хорошо.
func Finish(dataDir, installDir string, wait time.Duration, restartErr error,
	version func(context.Context) (string, error), stop, start func() error) error {
	p := ReadPending(dataDir)
	if p == nil {
		return restartErr
	}
	defer ClearPending(dataDir)
	reason := restartErr
	if reason == nil {
		reason = waitVersion(wait, p.To, version)
	}
	if reason == nil {
		return nil
	}
	if stop != nil {
		stop()
	}
	err := Rollback(installDir)
	if start != nil {
		if e := start(); e != nil {
			err = errors.Join(err, fmt.Errorf("запуск прежней версии: %w", e))
		}
	}
	f := Failed{From: p.From, To: p.To, Reason: reason.Error(), At: time.Now()}
	if err != nil {
		f.Reason += "; откат: " + err.Error()
	}
	writeJSON(failedPath(dataDir), f)
	return reason
}

func waitVersion(wait time.Duration, want string, version func(context.Context) (string, error)) error {
	end := time.Now().Add(wait)
	last := errors.New("служба не ответила")
	for {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		v, err := version(ctx)
		cancel()
		switch {
		case err != nil:
			last = err
		case v == want:
			return nil
		default:
			last = fmt.Errorf("служба ответила версией %s", v)
		}
		if time.Now().After(end) {
			return fmt.Errorf("новая служба не поднялась за %s: %w", wait, last)
		}
		time.Sleep(time.Second)
	}
}

// WaitVersion ждёт, пока служба ответит версией want (переезд на CrossWay).
func WaitVersion(wait time.Duration, want string, version func(context.Context) (string, error)) error {
	return waitVersion(wait, want, version)
}

// WriteFailed запоминает неудачное обновление, его покажет прежняя версия.
func WriteFailed(dir string, f Failed) error { return writeJSON(failedPath(dir), f) }
