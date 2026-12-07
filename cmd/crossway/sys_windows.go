package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// installService — служба пропала или не отвечает: переустановить программу на месте
// (с запросом прав администратора) и дождаться конца.
func installService() error {
	f, err := os.CreateTemp("", "crossway-setup-*.json")
	if err != nil {
		return err
	}
	f.Close()
	defer os.Remove(f.Name())
	if err := runElevated("--setup", f.Name()); err != nil {
		return err
	}
	if p := readProgress(f.Name()); p != nil && p.Error != "" {
		return errors.New(p.Error)
	}
	return nil
}

// runElevated запускает этот exe с правами администратора (запрос UAC) и ждёт конца.
func runElevated(args ...string) error {
	exe := selfExe()
	q := make([]string, len(args))
	for i, a := range args {
		q[i] = windows.EscapeArg(a)
	}
	ps := fmt.Sprintf("$p = Start-Process -FilePath '%s' -ArgumentList '%s' -Verb RunAs -WindowStyle Hidden -Wait -PassThru; exit $p.ExitCode",
		strings.ReplaceAll(exe, "'", "''"), strings.ReplaceAll(strings.Join(q, " "), "'", "''"))
	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-Command", ps)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	out, err := cmd.CombinedOutput()
	if err != nil {
		if strings.Contains(string(out), "canceled") || strings.Contains(string(out), "отменена") {
			return errors.New("отменено: Windows не дала прав администратора")
		}
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			return fmt.Errorf("не получилось (код %d)", ee.ExitCode())
		}
		return err
	}
	return nil
}

// afterUpdate — окно перезапущено после обновления, но файл на диске той же
// версии, что и старое окно: повторный перезапуск ничего не даст и зациклится.
// Если версия сменилась, следующее обновление снова перезапустит окно.
var afterUpdate bool

// waitParent: при запуске с --wait-pid N ждёт выхода процесса N (старого окна),
// иначе новый экземпляр отдал бы управление старому и закрылся.
func waitParent(args []string) {
	for i, a := range args {
		if a == "--from-version" && i+1 < len(args) {
			afterUpdate = args[i+1] == version
		}
		if a == "--wait-pid" && i+1 < len(args) {
			pid, err := strconv.Atoi(args[i+1])
			if err != nil {
				continue
			}
			if h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid)); err == nil {
				windows.WaitForSingleObject(h, 15_000)
				windows.CloseHandle(h)
			}
		}
	}
}

// relaunch запускает CrossWay.exe из папки программы (уже новую версию).
// Текущий файл после обновления переименован в .old, поэтому путь собирается заново.
func relaunch(hidden bool) error {
	exe := filepath.Join(filepath.Dir(selfExe()), exeName)
	args := []string{"--wait-pid", strconv.Itoa(os.Getpid()), "--from-version", version}
	if hidden {
		args = append(args, "--hidden")
	}
	return exec.Command(exe, args...).Start()
}

// saveAndShow кладёт файл в папку «Загрузки» пользователя и выделяет его в проводнике.
func saveAndShow(name string, data []byte) (string, error) {
	dir := filepath.Join(os.Getenv("USERPROFILE"), "Downloads")
	if p, err := windows.KnownFolderPath(windows.FOLDERID_Downloads, 0); err == nil {
		dir = p
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return "", err
	}
	exec.Command("explorer.exe", "/select,", path).Start()
	return path, nil
}

func openLogs() error {
	dir := filepath.Join(dataDir(), "logs")
	return exec.Command("explorer.exe", dir).Start()
}

// processes — уникальные имена exe запущенных программ, кроме системных.
func processes() []string {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return []string{}
	}
	defer windows.CloseHandle(snap)
	skip := map[string]bool{"system": true, "[system process]": true, "svchost.exe": true, "csrss.exe": true,
		"smss.exe": true, "wininit.exe": true, "winlogon.exe": true, "services.exe": true, "lsass.exe": true,
		"registry": true, "memory compression": true, "fontdrvhost.exe": true, "dwm.exe": true,
		"conhost.exe": true, "runtimebroker.exe": true, "xray-svc.exe": true, "xray-client.exe": true, "crossway.exe": true}
	out := []string{}
	var e windows.ProcessEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	for err = windows.Process32First(snap, &e); err == nil; err = windows.Process32Next(snap, &e) {
		// Имя как на диске (Telegram.exe): ядро сравнивает имена процессов с учётом регистра
		name := windows.UTF16ToString(e.ExeFile[:])
		low := strings.ToLower(name)
		if name != "" && !skip[low] && !slices.ContainsFunc(out, func(x string) bool { return strings.EqualFold(x, name) }) {
			out = append(out, name)
		}
	}
	slices.SortFunc(out, func(a, b string) int { return strings.Compare(strings.ToLower(a), strings.ToLower(b)) })
	return out
}

// userApps — программы, которые человек обычно выбирает для маршрута: запущены в его
// сеансе (не службы) и лежат не в папке Windows. Так из списка уходят svchost, ctfmon,
// службы VPN и драйверов, а Telegram в трее, Docker Desktop, WinSCP остаются.
// Если путь процесса узнать нельзя (запущен с правами администратора), он остаётся.
func userApps() []string {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return []string{}
	}
	defer windows.CloseHandle(snap)
	var mySession uint32
	windows.ProcessIdToSessionId(windows.GetCurrentProcessId(), &mySession)
	winDir := strings.ToLower(os.Getenv("SystemRoot"))
	if winDir == "" {
		winDir = `c:\windows`
	}
	winDir += `\`
	all := processes()
	out := []string{}
	var e windows.ProcessEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	for err = windows.Process32First(snap, &e); err == nil; err = windows.Process32Next(snap, &e) {
		name := windows.UTF16ToString(e.ExeFile[:])
		if !slices.Contains(all, name) || slices.Contains(out, name) {
			continue
		}
		var sess uint32
		if windows.ProcessIdToSessionId(e.ProcessID, &sess) != nil || sess != mySession {
			continue
		}
		if path := processPath(e.ProcessID); path != "" && strings.HasPrefix(strings.ToLower(path), winDir) {
			continue
		}
		out = append(out, name)
	}
	slices.SortFunc(out, func(a, b string) int { return strings.Compare(strings.ToLower(a), strings.ToLower(b)) })
	return out
}

// processPath — полный путь exe процесса или "", если его не отдают.
func processPath(pid uint32) string {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return ""
	}
	defer windows.CloseHandle(h)
	buf := make([]uint16, windows.MAX_LONG_PATH)
	n := uint32(len(buf))
	if windows.QueryFullProcessImageName(h, 0, &buf[0], &n) != nil {
		return ""
	}
	return windows.UTF16ToString(buf[:n])
}

const runKey = `Software\Microsoft\Windows\CurrentVersion\Run`

func autostart() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	_, _, err = k.GetStringValue(runName)
	return err == nil
}

func setAutostart(on bool) error {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	if !on {
		if err := k.DeleteValue(runName); err != nil && !errors.Is(err, registry.ErrNotExist) {
			return err
		}
		return nil
	}
	return k.SetStringValue(runName, `"`+selfExe()+`" --hidden`)
}

// migrateAutostart: автозапуск версий до 0.7 (XrayVPN, старая папка) или запись,
// которая ведёт не в эту папку, переводится на этот exe.
func migrateAutostart() {
	if !isInstalledCopy() {
		return
	}
	k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		return
	}
	defer k.Close()
	_, _, errOld := k.GetStringValue(legacyRunName)
	cur, _, errCur := k.GetStringValue(runName)
	want := `"` + selfExe() + `" --hidden`
	if errOld == nil || (errCur == nil && cur != want) {
		k.SetStringValue(runName, want)
		k.DeleteValue(legacyRunName)
	}
}
