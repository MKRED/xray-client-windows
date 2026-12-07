//go:build windows

// CrossWay — VPN-клиент на ядре Xray. Один exe в двух ролях:
//
//	CrossWay.exe                окно и значок в трее
//	CrossWay.exe --hidden       то же, свёрнутым в трей (автозапуск при входе)
//	(запуск диспетчером служб)  служба: ядро Xray, TUN и локальный прокси
//	CrossWay.exe debug          служба в консоли, без регистрации
//
// Ставит программу установщик Windows (CrossWay-<версия>-windows-amd64.msi): папку
// в Program Files, службу, ярлык в «Пуске» и запись в «Приложениях». Сам exe ничего
// не копирует и не регистрирует.
package main

import (
	"fmt"
	"os"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
)

var version = "0.0.0-dev"

func main() {
	if is, _ := svc.IsWindowsService(); is {
		exit(runService())
	}
	args := os.Args[1:]
	cmd := ""
	if len(args) > 0 {
		cmd = args[0]
	}
	if cmd == "debug" {
		attachConsole()
		exit(serve(nil, true))
	}
	runWindow(args)
}

func exit(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(0)
}

// attachConsole: exe собран как оконное приложение, поэтому для команд из консоли
// вывод подключается к консоли, из которой его запустили.
func attachConsole() {
	const attachParent = ^uint32(0) // ATTACH_PARENT_PROCESS
	proc := windows.NewLazySystemDLL("kernel32.dll").NewProc("AttachConsole")
	if r, _, _ := proc.Call(uintptr(attachParent)); r == 0 {
		return
	}
	if f, err := os.OpenFile("CONOUT$", os.O_WRONLY, 0); err == nil {
		os.Stdout, os.Stderr = f, f
	}
}
