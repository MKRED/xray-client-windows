// xray-svc — фоновая служба: держит ядро Xray и TUN, окно управляет ею через канал.
//
//	xray-svc install    зарегистрировать службу (автозапуск) и запустить
//	xray-svc uninstall  остановить и удалить службу
//	xray-svc debug      запустить в консоли, без службы
package main

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/mkred/xray-client-windows/internal/control"
	"github.com/mkred/xray-client-windows/internal/ipc"
	"github.com/mkred/xray-client-windows/internal/logx"
)

var version = "0.0.0-dev"

const serviceName = "XrayClient"

func main() {
	cmd := ""
	if len(os.Args) > 1 {
		cmd = os.Args[1]
	}
	var err error
	switch cmd {
	case "install":
		err = install()
	case "uninstall":
		err = uninstall()
	case "debug":
		err = serve(nil, true)
	case "restart":
		// запускается самой службой после обновления: остановить, запустить заново
		// и откатить файлы, если новая версия не поднялась
		err = restartAndVerify()
	case "":
		err = runService()
	default:
		err = fmt.Errorf("неизвестная команда %q: install, uninstall или debug", cmd)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// serve запускает контроллер и канал до сигнала в stop (или Ctrl+C в консоли).
func serve(stop <-chan struct{}, console bool) error {
	dir := dataDir()
	var out *os.File
	if console {
		out = os.Stdout
	}
	rot, err := logx.Setup(filepath.Join(dir, "logs", "app.log"), false, writerOrNil(out))
	if err != nil {
		return err
	}
	defer rot.Close()
	slog.Info("служба запущена", "version", version, "data", dir)

	c := control.New(dir, version, isElevated())
	if exe, err := os.Executable(); err == nil {
		c.InstallDir = filepath.Dir(exe)
	}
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
