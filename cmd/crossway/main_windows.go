//go:build windows

// CrossWay — VPN-клиент на ядре Xray. Один exe в нескольких ролях:
//
//	CrossWay.exe                окно и значок в трее (или служебный экран установки)
//	CrossWay.exe --hidden       то же, свёрнутым в трей (автозапуск при входе)
//	CrossWay.exe --uninstall    служебный экран удаления (из «Параметры → Приложения»)
//	(запуск диспетчером служб)  служба: ядро Xray, TUN и локальный прокси
//	CrossWay.exe install        установить в Program Files (из консоли администратора)
//	CrossWay.exe uninstall      удалить программу, настройки остаются
//	CrossWay.exe debug          служба в консоли, без регистрации
//
// Служебные: --setup и --remove (их запускает окно с правами администратора) и
// restart (его запускает служба после обновления).
package main

import (
	"fmt"
	"os"
	"slices"
	"strconv"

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
	switch cmd {
	case "restart":
		// запускается самой службой после обновления: остановить, запустить заново
		// и откатить файлы, если новая версия не поднялась
		exit(restartAndVerify())
	case "--setup":
		exit(setup(argAfter(args, "--setup"), slices.Contains(args, "--desktop")))
	case "--remove":
		keep, _ := strconv.Atoi(argAfter(args, "--keep-pid"))
		exit(remove(argAfter(args, "--remove"), slices.Contains(args, "--purge"), uint32(keep)))
	case "install":
		attachConsole()
		err := setup("", false)
		if err == nil {
			fmt.Println("CrossWay установлен в", installDir())
		}
		exit(err)
	case "uninstall":
		attachConsole()
		err := remove("", false, 0)
		if err == nil {
			fmt.Println("CrossWay удалён, настройки остались в", dataDir())
		}
		exit(err)
	case "debug":
		attachConsole()
		exit(serve(nil, true))
	}
	runWindow(args)
}

func argAfter(args []string, name string) string {
	for i, a := range args {
		if a == name && i+1 < len(args) {
			return args[i+1]
		}
	}
	return ""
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
