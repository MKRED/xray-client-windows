//go:build windows

package main

import (
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// Имена программы. Канал службы (\\.\pipe\xray-client) прежний: по нему окно 0.6.x
// узнаёт, что служба уже новой версии, когда обновляется на CrossWay.
const (
	appName       = "CrossWay"
	exeName       = "CrossWay.exe"
	serviceName   = "CrossWay"
	publisher     = "MKRED"
	uninstallKey  = `Software\Microsoft\Windows\CurrentVersion\Uninstall\CrossWay`
	legacyService = "XrayClient" // служба версий до 0.7 (xray-svc.exe)
	legacyData    = "XrayClient" // их папка в ProgramData
	legacyRunName = "XrayVPN"    // их автозапуск окна
	runName       = "CrossWay"
)

func programData() string {
	if p, err := windows.KnownFolderPath(windows.FOLDERID_ProgramData, 0); err == nil {
		return p
	}
	if base := os.Getenv("ProgramData"); base != "" {
		return base
	}
	return `C:\ProgramData`
}

// dataDir — %ProgramData%\CrossWay: настройки, логи, скачанные обновления. Пока папку
// версий до 0.7 не удалось перенести (её держит другой процесс), работаем в ней.
func dataDir() string {
	d := filepath.Join(programData(), appName)
	if _, err := os.Stat(d); err != nil {
		if _, err := os.Stat(legacyDataDir()); err == nil {
			return legacyDataDir()
		}
	}
	return d
}

func legacyDataDir() string { return filepath.Join(programData(), legacyData) }

// installDir — куда ставится программа: C:\Program Files\CrossWay.
func installDir() string {
	base, err := windows.KnownFolderPath(windows.FOLDERID_ProgramFiles, 0)
	if err != nil || base == "" {
		base = os.Getenv("ProgramFiles")
	}
	if base == "" {
		base = `C:\Program Files`
	}
	return filepath.Join(base, appName)
}

func installedExe() string { return filepath.Join(installDir(), exeName) }

// selfExe — полный путь этого exe.
func selfExe() string {
	p, err := os.Executable()
	if err != nil {
		return ""
	}
	if r, err := filepath.EvalSymlinks(p); err == nil {
		p = r
	}
	return p
}

func samePath(a, b string) bool {
	return strings.EqualFold(filepath.Clean(a), filepath.Clean(b))
}

// isInstalledCopy — этот процесс запущен из папки установки.
func isInstalledCopy() bool { return samePath(filepath.Dir(selfExe()), installDir()) }

// installed — установленная версия по записи в «Приложениях». ok=false, если
// программы нет (или запись есть, а файла уже нет).
func installed() (ver string, ok bool) {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, uninstallKey, registry.QUERY_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return "", false
	}
	defer k.Close()
	ver, _, _ = k.GetStringValue("DisplayVersion")
	if _, err := os.Stat(installedExe()); err != nil {
		return "", false
	}
	return ver, true
}

func isElevated() bool { return windows.GetCurrentProcessToken().IsElevated() }
