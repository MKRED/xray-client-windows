//go:build windows

package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/mkred/xray-client-windows/internal/ipc"
)

// App — методы, которые вызывает страница окна.
type App struct {
	client *ipc.Client // долгие действия: подключение, пинг, подписка
	fast   *ipc.Client // состояние и лог, чтобы не ждать долгие действия
	win    *application.WebviewWindow
	app    *application.App

	restarted bool // окно уже перезапускалось ради новой версии
	mode      Mode

	mu         sync.Mutex
	jobFile    string // файл хода установки или удаления
	jobRunning bool
	jobErr     string
}

// Call передаёт вызов службе и возвращает ответ как JSON.
func (a *App) Call(method, params string) (string, error) {
	var p any
	if params != "" {
		p = json.RawMessage(params)
	}
	timeout := 10 * time.Second
	switch method {
	case "connect", "refresh", "saveSettings", "ping", "setBypassRu", "updateGeo", "setMode", "saveBlock", "exportLogs":
		timeout = 90 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cl := a.client
	if method == "status" || method == "logs" || method == "stats" || method == "qualityHist" {
		cl = a.fast
	}
	var out json.RawMessage
	if err := cl.Call(ctx, method, p, &out); err != nil {
		return "", err
	}
	return string(out), nil
}

// SaveLogs просит у службы архив логов, кладёт его в «Загрузки» и показывает в проводнике.
func (a *App) SaveLogs() (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	var z struct {
		Name string
		Data []byte
	}
	if err := a.client.Call(ctx, "exportLogs", nil, &z); err != nil {
		return "", err
	}
	return saveAndShow(z.Name, z.Data)
}

// Version — версия окна.
func (a *App) Version() string { return version }

// InstallService устанавливает и запускает службу (запрос прав администратора).
func (a *App) InstallService() error { return installService() }

// OpenLogs открывает папку логов в проводнике.
func (a *App) OpenLogs() error { return openLogs() }

// Processes — имена запущенных программ для выбора в раздельном туннелировании.
func (a *App) Processes() []string { return processes() }

// Apps — только программы пользователя из запущенных (без служб и системных), для маршрутов.
func (a *App) Apps() []string { return userApps() }

// Autostart — запускается ли окно (в трее) при входе в Windows.
func (a *App) Autostart() bool { return autostart() }

// SetAutostart включает или выключает запуск при входе.
func (a *App) SetAutostart(on bool) error { return setAutostart(on) }

// RestartWindow перезапускает окно из новой версии файла после обновления службы.
// Срабатывает один раз за жизнь процесса, чтобы не зациклиться.
func (a *App) RestartWindow() error {
	if a.restarted || afterUpdate {
		return nil
	}
	a.restarted = true
	hidden := a.win != nil && !a.win.IsVisible()
	if err := relaunch(hidden); err != nil {
		return err
	}
	a.app.Quit()
	return nil
}

// Mode — что показывать: обычное окно или служебный экран (установка, обновление, удаление).
func (a *App) Mode() Mode { return a.mode }

// LegacyRunning — открыто ли окно прежней версии (до 0.7): перед установкой его надо закрыть.
func (a *App) LegacyRunning() bool { return a.mode.LegacyDir != "" && runningIn(a.mode.LegacyDir) }

// Setup ставит программу (или обновляет установленную) этим exe: запрос прав
// администратора, дальше ход виден в Progress.
func (a *App) Setup(desktop bool) error {
	args := []string{}
	if desktop {
		args = append(args, "--desktop")
	}
	return a.startJob("--setup", args...)
}

// Remove удаляет программу; purge — вместе с настройками и логами.
func (a *App) Remove(purge bool) error {
	// окно в трее закрывается само по просьбе, а не силой
	if askTrayQuit() {
		time.Sleep(1500 * time.Millisecond)
	}
	args := []string{}
	if purge {
		args = append(args, "--purge")
	}
	return a.startJob("--remove", args...)
}

func (a *App) startJob(kind string, extra ...string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.jobRunning {
		return errors.New("уже идёт")
	}
	f, err := os.CreateTemp("", "crossway-job-*.json")
	if err != nil {
		return err
	}
	f.Close()
	os.Remove(f.Name())
	a.jobFile, a.jobRunning, a.jobErr = f.Name(), true, ""
	go func() {
		err := runElevated(append([]string{kind, f.Name()}, extra...)...)
		a.mu.Lock()
		a.jobRunning = false
		if err != nil {
			a.jobErr = err.Error()
		}
		a.mu.Unlock()
	}()
	return nil
}

// Progress — ход установки или удаления: шаг, готово, ошибка.
func (a *App) Progress() progress {
	a.mu.Lock()
	file, running, jerr := a.jobFile, a.jobRunning, a.jobErr
	a.mu.Unlock()
	p := progress{Total: 4}
	if file != "" {
		if r := readProgress(file); r != nil {
			p = *r
		}
	}
	// процесс с правами закончился, а «готово» не записал: отказ UAC или падение
	if !running && file != "" && !p.Done {
		p.Done = true
		p.Error = jerr
		if p.Error == "" {
			p.Error = "прервалось, подробности в логе"
		}
	}
	return p
}

// OpenInstalled открывает установленную программу и закрывает это окно. done — после
// установки или обновления: окно подскажет, что скачанный файл больше не нужен.
func (a *App) OpenInstalled(done bool) error {
	args := []string{}
	if done {
		args = append(args, "--installed-from", selfExe())
		if a.mode.LegacyDir != "" {
			args = append(args, "--old-dir", a.mode.LegacyDir)
		}
	}
	if err := exec.Command(installedExe(), args...).Start(); err != nil {
		return err
	}
	a.app.Quit()
	return nil
}

// Quit закрывает окно (служебный экран).
func (a *App) Quit() { a.app.Quit() }

// ShowFile показывает файл или папку в проводнике.
func (a *App) ShowFile(path string) error {
	if fi, err := os.Stat(path); err == nil && fi.IsDir() {
		return exec.Command("explorer.exe", path).Start()
	}
	return exec.Command("explorer.exe", "/select,", path).Start()
}

// ReleaseNotes — что нового в версии (из релиза на GitHub), пустая строка, если не вышло.
func (a *App) ReleaseNotes(ver string) []string { return releaseNotes(ver) }
