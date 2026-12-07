//go:build windows

package main

import (
	"log/slog"
	"os"
	"path/filepath"

	"github.com/mkred/xray-client-windows/internal/control"
	"github.com/mkred/xray-client-windows/internal/ipc"
	"github.com/mkred/xray-client-windows/internal/logx"
)

// serve запускает контроллер и канал до сигнала в stop (или Ctrl+C в консоли).
func serve(stop <-chan struct{}, console bool) error {
	dir := dataDir()
	moveLegacyData()
	var out *os.File
	if console {
		out = os.Stdout
	}
	rot, err := logx.Setup(filepath.Join(dir, "logs", "app.log"), false, writerOrNil(out))
	if err != nil {
		return err
	}
	defer rot.Close()
	exe := selfExe()
	slog.Info("служба запущена", "version", version, "data", dir, "exe", exe)
	// драйвер TUN внутри exe: выложить рядом, если его там нет или он другой
	if err := ensureWintun(filepath.Dir(exe)); err != nil {
		slog.Error("wintun.dll", "err", err)
	}
	refreshUninstallEntry()

	c := control.New(dir, version, isElevated())
	c.InstallDir = filepath.Dir(exe)
	c.Restart = spawnRestart
	l, err := ipc.Listen(ipc.DefaultAddr)
	if err != nil {
		slog.Error("канал управления", "err", err)
		return err
	}
	go ipc.Serve(l, c.Handle)
	go c.Run()

	if stop == nil {
		stop = interrupted()
	}
	<-stop
	l.Close()
	c.Close()
	slog.Info("служба остановлена")
	return nil
}
