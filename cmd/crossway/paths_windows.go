//go:build windows

package main

import (
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

// Имена программы. Канал службы (\\.\pipe\xray-client) остался прежним.
const (
	appName       = "CrossWay"
	exeName       = "CrossWay.exe"
	serviceName   = "CrossWay"
	legacyData    = "XrayClient" // папка версий до 0.7 в ProgramData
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

// installDir — куда её ставит установщик: C:\Program Files\CrossWay.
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

func isElevated() bool { return windows.GetCurrentProcessToken().IsElevated() }
