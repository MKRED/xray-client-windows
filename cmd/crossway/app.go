//go:build windows

package main

import (
	"context"
	"encoding/json"
	"sync/atomic"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/mkred/xray-client-windows/internal/ipc"
	"github.com/mkred/xray-client-windows/internal/update"
)

// App — методы, которые вызывает страница окна.
type App struct {
	client *ipc.Client // долгие действия: подключение, пинг, подписка
	fast   *ipc.Client // состояние и лог, чтобы не ждать долгие действия
	win    *application.WebviewWindow
	app    *application.App

	repairing atomic.Bool // идёт восстановление: просьба службы закрыть окно — не к нам
}

// Call передаёт вызов службе и возвращает ответ как JSON.
func (a *App) Call(method, params string) (string, error) {
	var p any
	if params != "" {
		p = json.RawMessage(params)
	}
	timeout := 10 * time.Second
	switch method {
	case "connect", "refresh", "saveSettings", "ping", "setBypassRu", "updateGeo", "setMode", "saveBlock", "exportLogs", "checkUpdate", "applyUpdate":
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

// InstallService восстанавливает и запускает службу через установщик Windows
// (запрос прав администратора).
func (a *App) InstallService() error {
	a.repairing.Store(true)
	defer time.AfterFunc(5*time.Second, func() { a.repairing.Store(false) })
	return repair()
}

// OpenLogs открывает папку логов в проводнике.
func (a *App) OpenLogs() error { return openLogs() }

// Processes — имена запущенных программ для выбора в раздельном туннелировании.
func (a *App) Processes() []string { return processes() }

// Apps — только программы пользователя из запущенных (без служб и системных), для маршрутов.
func (a *App) Apps() []string { return userApps() }

// AppIcons — значки запущенных программ (имя exe в нижнем регистре → data:image/png).
func (a *App) AppIcons(names []string) map[string]string { return appIcons(names) }

// Autostart — запускается ли окно (в трее) при входе в Windows.
func (a *App) Autostart() bool { return autostart() }

// SetAutostart включает или выключает запуск при входе.
func (a *App) SetAutostart(on bool) error { return setAutostart(on) }

// ReleaseNotes — что нового в версии (из релиза на GitHub), пустая строка, если не вышло.
func (a *App) ReleaseNotes(ver string) []string {
	return update.Notes(context.Background(), update.ReleaseAPI, ver)
}

func (a *App) OpenGitHub() error {
	return a.app.Browser.OpenURL("https://github.com/MKRED/xray-client-windows")
}
