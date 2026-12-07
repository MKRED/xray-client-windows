//go:build windows

package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"

	"github.com/mkred/xray-client-windows/internal/update"
)

// Mode — что показывает окно. Mode пустой — обычное окно; install — exe не
// установлен; update — exe новее установленного; uninstall — удаление из «Приложений».
type Mode struct {
	Mode       string `json:"mode"`
	Version    string `json:"version"`
	Installed  string `json:"installed,omitempty"` // установленная версия (для update)
	Exe        string `json:"exe"`                 // этот файл
	InstallDir string `json:"installDir"`          // куда ставится
	DataDir    string `json:"dataDir"`             // настройки и логи
	LegacyDir  string `json:"legacyDir,omitempty"` // папка версии до 0.7, если она есть
	FromCopy   string `json:"fromCopy,omitempty"`  // обычное окно сразу после установки: скачанный файл
	OldDir     string `json:"oldDir,omitempty"`    // обычное окно после переезда с версии до 0.7
	Elevated   bool   `json:"elevated,omitempty"`
}

// windowMode решает, что показать. ok=false — этот exe не нужен: открыто окно
// установленной программы той же или более новой версии.
func windowMode(args []string) (Mode, bool) {
	m := Mode{Version: version, Exe: selfExe(), InstallDir: installDir(), DataDir: dataDir(), Elevated: isElevated()}
	if slices.Contains(args, "--uninstall") {
		m.Mode = "uninstall"
		return m, true
	}
	if isInstalledCopy() {
		m.FromCopy = argAfter(args, "--installed-from")
		m.OldDir = argAfter(args, "--old-dir")
		return m, true
	}
	iv, ok := installed()
	if !ok {
		m.Mode = "install"
		if p := servicePath(legacyService); p != "" {
			m.LegacyDir = filepath.Dir(p)
		}
		return m, true
	}
	m.Installed = iv
	// новее установленной (или сборка разработчика другой версии) — предложить обновить
	if iv != version && !update.Newer(iv, version) {
		m.Mode = "update"
		return m, true
	}
	// та же или старее: открыть установленную и закрыться
	pass := []string{}
	if slices.Contains(args, "--hidden") {
		pass = append(pass, "--hidden")
	}
	// старая папка версии до 0.7 (окно 0.6.x перезапустило свой xray-client.exe)
	if _, err := os.Stat(filepath.Join(filepath.Dir(m.Exe), "xray-svc.exe")); err == nil {
		pass = append(pass, "--old-dir", filepath.Dir(m.Exe))
	}
	if err := exec.Command(installedExe(), pass...).Start(); err != nil {
		return m, true // не вышло — пусть хотя бы покажется это окно
	}
	return m, false
}

func windowTitle(m Mode) string {
	switch m.Mode {
	case "install":
		return appName + " — установка"
	case "update":
		return appName + " — обновление"
	case "uninstall":
		return appName + " — удаление"
	}
	return appName
}

func readProgress(path string) *progress {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var p progress
	if json.Unmarshal(raw, &p) != nil {
		return nil
	}
	return &p
}

func releaseNotes(ver string) []string {
	return update.Notes(context.Background(), update.ReleaseAPI, ver)
}
