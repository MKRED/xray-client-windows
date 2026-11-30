//go:build windows

// xray-client — окно и значок в трее. Ядро живёт в службе xray-svc,
// окно только показывает состояние и передаёт команды через канал.
package main

import (
	"context"
	"embed"
	"io/fs"
	"log/slog"
	"os"
	"slices"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"github.com/mkred/xray-client-windows/internal/api"
	"github.com/mkred/xray-client-windows/internal/ipc"
)

var version = "0.0.0-dev"

//go:embed frontend
var assets embed.FS

// Иконка окна и панели задач. Иконку самого файла .exe кладёт ресурс res/app.rc (собирается в CI).
//
//go:embed res/appicon.png
var appIcon []byte

// Цвет верхней панели окна — фон интерфейса, чтобы окно было тёмным целиком
var titleBar = application.NewRGBPtr(0x0F, 0x11, 0x15)

func main() {
	front, _ := fs.Sub(assets, "frontend")
	hidden := slices.Contains(os.Args[1:], "--hidden")
	waitParent() // после обновления дождаться выхода старого окна
	a := &App{client: ipc.NewClient(ipc.DefaultAddr), fast: ipc.NewClient(ipc.DefaultAddr)}

	app := application.New(application.Options{
		Name:        "Xray VPN",
		Description: "VPN-клиент на ядре Xray",
		Icon:        appIcon,
		Services:    []application.Service{application.NewService(a)},
		Assets:      application.AssetOptions{Handler: application.AssetFileServerFS(front)},
		Windows:     application.WindowsOptions{DisableQuitOnLastWindowClosed: true},
		SingleInstance: &application.SingleInstanceOptions{
			UniqueID:               "com.mkred.xray-client",
			OnSecondInstanceLaunch: func(application.SecondInstanceData) { a.show() },
		},
	})

	a.app = app
	w := app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:            "Xray VPN",
		Width:            980,
		Height:           680,
		MinWidth:         420,
		MinHeight:        520,
		BackgroundColour: application.NewRGB(0x0F, 0x11, 0x15),
		// Системная панель, но тёмная и в цвет окна: перетаскивание, привязка к краям
		// и Win+стрелки работают как обычно. На Windows 10 свой цвет не поддерживается —
		// там панель просто тёмная.
		Windows: application.WindowsWindow{
			Theme: application.Dark,
			CustomTheme: application.ThemeSettings{
				DarkModeActive:   &application.WindowTheme{TitleBarColour: titleBar, TitleTextColour: application.NewRGBPtr(0xE7, 0xE9, 0xEE)},
				DarkModeInactive: &application.WindowTheme{TitleBarColour: titleBar, TitleTextColour: application.NewRGBPtr(0x9A, 0xA1, 0xAD)},
			},
		},
		Hidden: hidden,
		URL:    "/",
	})
	// Крестик прячет окно в трей: VPN продолжает работать в службе
	w.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		e.Cancel()
		w.Hide()
	})
	a.win = w

	tray := app.SystemTray.New()
	tray.SetIcon(trayIcon(false))
	tray.SetTooltip("Xray VPN")
	menu := app.NewMenu()
	menu.Add("Открыть").OnClick(func(*application.Context) { a.show() })
	toggle := menu.Add("Подключить")
	toggle.OnClick(func(*application.Context) { a.toggle() })
	menu.AddSeparator()
	menu.Add("Выход").OnClick(func(*application.Context) { app.Quit() })
	tray.SetMenu(menu)
	tray.OnClick(a.show)

	// Значок и пункт меню следуют за состоянием службы
	go func() {
		last := ""
		for {
			st, err := a.status(context.Background())
			key, tip, label := "none", "Xray VPN: служба не запущена", "Подключить"
			if err == nil {
				key = st.State
				switch st.State {
				case "on":
					tip, label = "Xray VPN: подключено", "Отключить"
					for _, s := range st.Servers {
						if s.ID == st.Current {
							tip += "\n" + s.Name
						}
					}
				case "connecting":
					tip = "Xray VPN: подключение…"
				case "error":
					tip = "Xray VPN: ошибка"
				default:
					tip = "Xray VPN: отключено"
				}
				key += tip
			}
			if key != last {
				tray.SetIcon(trayIcon(err == nil && st.State == "on"))
				tray.SetTooltip(tip)
				toggle.SetLabel(label)
				menu.Update()
				last = key
			}
			time.Sleep(2 * time.Second)
		}
	}()

	if err := app.Run(); err != nil {
		slog.Error("окно", "err", err)
		os.Exit(1)
	}
}

func (a *App) status(ctx context.Context) (api.Status, error) {
	var st api.Status
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	err := a.fast.Call(ctx, "status", nil, &st)
	return st, err
}

func (a *App) show() {
	if a.win == nil {
		return
	}
	a.win.Show()
	a.win.Restore()
	a.win.Focus()
}

func (a *App) toggle() {
	st, err := a.status(context.Background())
	if err != nil {
		a.show()
		return
	}
	method := "connect"
	if st.State == "on" {
		method = "disconnect"
	}
	go a.client.Call(context.Background(), method, nil, nil)
}
