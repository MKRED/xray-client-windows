//go:build windows

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"github.com/go-ole/go-ole"
	"github.com/go-ole/go-ole/oleutil"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"github.com/mkred/xray-client-windows/internal/update"
)

// Установка, обновление из файла, удаление и переезд с версий до 0.7. Всё это делает
// отдельный процесс с правами администратора («CrossWay.exe --setup …», «--remove …»
// или «restart» от службы), а окно показывает его ход по файлу прогресса.

// progress — ход работы для окна: номер шага, готово или ошибка.
type progress struct {
	path  string
	Step  int    `json:"step"`
	Total int    `json:"total"`
	Done  bool   `json:"done"`
	Error string `json:"error,omitempty"`
}

func newProgress(path string, total int) *progress {
	p := &progress{path: path, Total: total}
	p.save()
	return p
}

func (p *progress) step(n int) { p.Step = n; p.save() }

func (p *progress) finish(err error) {
	p.Done = true
	if err != nil {
		p.Error = err.Error()
	}
	p.save()
}

func (p *progress) save() {
	if p == nil || p.path == "" {
		return
	}
	raw, _ := json.Marshal(p)
	tmp := p.path + ".tmp"
	if os.WriteFile(tmp, raw, 0o644) == nil {
		os.Rename(tmp, p.path)
	}
}

// moveLegacyData переносит настройки версий до 0.7 (%ProgramData%\XrayClient) в
// %ProgramData%\CrossWay, если новой папки ещё нет.
func moveLegacyData() {
	if _, err := os.Stat(filepath.Join(programData(), appName)); err == nil {
		return
	}
	if _, err := os.Stat(legacyDataDir()); err != nil {
		return
	}
	os.Rename(legacyDataDir(), filepath.Join(programData(), appName))
}

// replaceFile кладёт src в dst. Занятый dst (работающий exe) переименовывается в .old,
// его удалит служба при следующем запуске.
func replaceFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	hadOld := false
	if _, err := os.Stat(dst); err == nil {
		os.Remove(dst + ".old")
		if err := os.Rename(dst, dst+".old"); err != nil {
			return err
		}
		hadOld = true
	}
	out, err := os.Create(dst)
	if err == nil {
		_, err = io.Copy(out, in)
		if cerr := out.Close(); err == nil {
			err = cerr
		}
	}
	if err != nil {
		os.Remove(dst)
		if hadOld {
			os.Rename(dst+".old", dst)
		}
	}
	return err
}

// installFiles копирует этот exe в Program Files\CrossWay и кладёт рядом wintun.dll.
func installFiles() error {
	dir := installDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if self := selfExe(); !samePath(self, installedExe()) {
		if err := replaceFile(self, installedExe()); err != nil {
			return fmt.Errorf("копирование в %s: %w", dir, err)
		}
	}
	return ensureWintun(dir)
}

func fileSizeKB(paths ...string) uint32 {
	var n int64
	for _, p := range paths {
		if fi, err := os.Stat(p); err == nil {
			n += fi.Size()
		}
	}
	return uint32(n / 1024)
}

// writeUninstallEntry — строка программы в «Параметры → Приложения».
func writeUninstallEntry() error {
	k, _, err := registry.CreateKey(registry.LOCAL_MACHINE, uninstallKey, registry.ALL_ACCESS|registry.WOW64_64KEY)
	if err != nil {
		return fmt.Errorf("запись в «Приложения»: %w", err)
	}
	defer k.Close()
	exe := installedExe()
	for name, v := range map[string]string{
		"DisplayName":     appName,
		"DisplayVersion":  version,
		"Publisher":       publisher,
		"DisplayIcon":     exe + ",0",
		"InstallLocation": installDir(),
		"UninstallString": `"` + exe + `" --uninstall`,
		"URLInfoAbout":    "https://github.com/MKRED/xray-client-windows",
		"InstallDate":     time.Now().Format("20060102"),
	} {
		if err := k.SetStringValue(name, v); err != nil {
			return err
		}
	}
	k.SetDWordValue("NoModify", 1)
	k.SetDWordValue("NoRepair", 1)
	k.SetDWordValue("EstimatedSize", fileSizeKB(exe, filepath.Join(installDir(), "wintun.dll")))
	return nil
}

// refreshUninstallEntry — служба после обновления правит версию и размер в «Приложениях».
func refreshUninstallEntry() {
	if !isInstalledCopy() {
		return
	}
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, uninstallKey, registry.SET_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return
	}
	defer k.Close()
	k.SetStringValue("DisplayVersion", version)
	k.SetDWordValue("EstimatedSize", fileSizeKB(installedExe(), filepath.Join(installDir(), "wintun.dll")))
}

func deleteUninstallEntry() {
	registry.DeleteKey(registry.LOCAL_MACHINE, uninstallKey)
}

func startMenuLink() string {
	dir, err := windows.KnownFolderPath(windows.FOLDERID_CommonPrograms, 0)
	if err != nil {
		dir = filepath.Join(programData(), `Microsoft\Windows\Start Menu\Programs`)
	}
	return filepath.Join(dir, appName+".lnk")
}

func desktopLink() string {
	dir, err := windows.KnownFolderPath(windows.FOLDERID_PublicDesktop, 0)
	if err != nil {
		dir = filepath.Join(os.Getenv("PUBLIC"), "Desktop")
	}
	return filepath.Join(dir, appName+".lnk")
}

// makeShortcut создаёт ярлык .lnk на установленный exe (через WScript.Shell).
func makeShortcut(link string) error {
	if err := ole.CoInitializeEx(0, ole.COINIT_APARTMENTTHREADED); err != nil {
		var oe *ole.OleError
		// S_FALSE: COM в этом потоке уже инициализирован
		if !errors.As(err, &oe) || oe.Code() != 1 {
			return err
		}
	}
	defer ole.CoUninitialize()
	unk, err := oleutil.CreateObject("WScript.Shell")
	if err != nil {
		return err
	}
	defer unk.Release()
	sh, err := unk.QueryInterface(ole.IID_IDispatch)
	if err != nil {
		return err
	}
	defer sh.Release()
	v, err := oleutil.CallMethod(sh, "CreateShortcut", link)
	if err != nil {
		return err
	}
	sc := v.ToIDispatch()
	defer sc.Release()
	exe := installedExe()
	for k, val := range map[string]string{"TargetPath": exe, "WorkingDirectory": installDir(),
		"IconLocation": exe + ",0", "Description": "VPN CrossWay"} {
		if _, err := oleutil.PutProperty(sc, k, val); err != nil {
			return err
		}
	}
	_, err = oleutil.CallMethod(sc, "Save")
	return err
}

// setup — установка или обновление установленной программы этим exe (с правами
// администратора). Шаги: файлы, служба, «Приложения», ярлыки.
func setup(progPath string, desktop bool) error {
	p := newProgress(progPath, 4)
	err := doSetup(p, desktop)
	p.finish(err)
	return err
}

func doSetup(p *progress, desktop bool) error {
	if !isElevated() {
		return errors.New("нужны права администратора")
	}
	p.step(1)
	prev, wasInstalled := installed()
	// Версия до 0.7 (служба XrayClient): останавливаем её, удаляем после успеха
	legacy := serviceExists(legacyService)
	if legacy {
		// окно прежней версии (xray-client.exe в трее) закрываем: его заменит окно CrossWay
		if p := servicePath(legacyService); p != "" {
			killInDir(filepath.Dir(p))
		}
		stopService(legacyService)
	}
	moveLegacyData()
	os.MkdirAll(dataDir(), 0o755)
	upgrade := wasInstalled && serviceExists(serviceName)
	if upgrade {
		update.ClearPending(dataDir())
		if err := update.WritePending(dataDir(), update.Pending{From: prev, To: version}); err != nil {
			return err
		}
		stopService(serviceName)
	}
	fail := func(err error) error {
		if legacy {
			startService(legacyService)
		}
		return err
	}
	if err := installFiles(); err != nil {
		update.ClearPending(dataDir())
		if upgrade {
			startService(serviceName)
		}
		return fail(err)
	}

	p.step(2)
	err := registerService(installedExe())
	if err == nil {
		err = startService(serviceName)
	}
	if upgrade {
		// новая служба должна ответить своей версией, иначе вернётся прежний файл
		stop := func() error { return stopService(serviceName) }
		start := func() error { return startService(serviceName) }
		if err := update.Finish(dataDir(), installDir(), 30*time.Second, err, serviceVersion, stop, start); err != nil {
			return err
		}
	} else {
		if err == nil {
			err = waitServiceUp(30 * time.Second)
		}
		if err != nil {
			return fail(err)
		}
	}

	p.step(3)
	if err := writeUninstallEntry(); err != nil {
		return err
	}
	p.step(4)
	if err := makeShortcut(startMenuLink()); err != nil {
		return fmt.Errorf("ярлык в «Пуске»: %w", err)
	}
	if desktop {
		if err := makeShortcut(desktopLink()); err != nil {
			return fmt.Errorf("ярлык на рабочем столе: %w", err)
		}
	}
	if legacy {
		deleteService(legacyService)
	}
	return nil
}

// remove — удаление программы (с правами администратора). keep — процесс окна
// удаления, его не закрываем. purge — удалить и настройки с логами.
func remove(progPath string, purge bool, keep uint32) error {
	p := newProgress(progPath, 4)
	err := doRemove(p, purge, keep)
	p.finish(err)
	return err
}

func doRemove(p *progress, purge bool, keep uint32) error {
	if !isElevated() {
		return errors.New("нужны права администратора")
	}
	p.step(1)
	var errs []error
	if err := deleteService(serviceName); err != nil {
		errs = append(errs, err)
	}
	deleteService(legacyService)
	killOthers(keep)

	p.step(2)
	os.Remove(startMenuLink())
	os.Remove(desktopLink())
	if k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.SET_VALUE); err == nil {
		k.DeleteValue(runName)
		k.DeleteValue(legacyRunName)
		k.Close()
	}

	p.step(3)
	deleteUninstallEntry()

	p.step(4)
	if purge {
		if err := os.RemoveAll(dataDir()); err != nil {
			errs = append(errs, err)
		}
		os.RemoveAll(legacyDataDir())
	}
	// Папку программы удаляет cmd через пару секунд, когда окно удаления закроется
	if err := deleteLater(installDir()); err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// killOthers закрывает остальные окна CrossWay (значок в трее), кроме этого процесса и keep.
func killOthers(keep uint32) {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return
	}
	defer windows.CloseHandle(snap)
	me := windows.GetCurrentProcessId()
	var e windows.ProcessEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	for err = windows.Process32First(snap, &e); err == nil; err = windows.Process32Next(snap, &e) {
		if e.ProcessID == me || e.ProcessID == keep || !strings.EqualFold(windows.UTF16ToString(e.ExeFile[:]), exeName) {
			continue
		}
		if h, err := windows.OpenProcess(windows.PROCESS_TERMINATE|windows.SYNCHRONIZE, false, e.ProcessID); err == nil {
			windows.TerminateProcess(h, 0)
			windows.WaitForSingleObject(h, 3000)
			windows.CloseHandle(h)
		}
	}
}

// killInDir закрывает процессы, чей exe лежит в папке dir (кроме этого).
func killInDir(dir string) {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return
	}
	defer windows.CloseHandle(snap)
	me := windows.GetCurrentProcessId()
	var e windows.ProcessEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	for err = windows.Process32First(snap, &e); err == nil; err = windows.Process32Next(snap, &e) {
		if e.ProcessID == me {
			continue
		}
		if p := processPath(e.ProcessID); p == "" || !samePath(filepath.Dir(p), dir) || strings.HasSuffix(strings.ToLower(p), "xray-svc.exe") {
			continue
		}
		if h, err := windows.OpenProcess(windows.PROCESS_TERMINATE|windows.SYNCHRONIZE, false, e.ProcessID); err == nil {
			windows.TerminateProcess(h, 0)
			windows.WaitForSingleObject(h, 3000)
			windows.CloseHandle(h)
		}
	}
}

// deleteLater удаляет папку отдельным процессом cmd: пробует раз в 2 секунды, пока
// открыто окно удаления (его exe лежит в этой папке), но не дольше 10 минут.
func deleteLater(dir string) error {
	if _, err := os.Stat(dir); err != nil {
		return nil
	}
	cmd := exec.Command("cmd.exe")
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CmdLine:       fmt.Sprintf(`cmd.exe /d /q /c "for /l %%i in (1,1,300) do (ping -n 3 127.0.0.1 >nul & rmdir /s /q "%[1]s" 2>nul & if not exist "%[1]s" exit)"`, dir),
		CreationFlags: windows.CREATE_NO_WINDOW | windows.CREATE_NEW_PROCESS_GROUP,
	}
	cmd.Dir = os.TempDir()
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

// migrateFromLegacy — переезд версии до 0.7 на CrossWay. Запускается службой
// XrayClient после того, как она подменила свои файлы этим exe («xray-svc.exe restart»).
// Служба XrayClient → CrossWay, файлы → Program Files\CrossWay, настройки →
// %ProgramData%\CrossWay. Если новая служба не ответила за 30 секунд, всё возвращается.
func migrateFromLegacy() error {
	oldDir := filepath.Dir(selfExe())
	time.Sleep(time.Second) // дать старой службе ответить окну
	pend := update.ReadPending(legacyDataDir())
	update.ClearPending(legacyDataDir())
	stopService(legacyService)
	moveLegacyData()
	to := version
	from := ""
	if pend != nil {
		from = pend.From
	}

	err := installFiles()
	if err == nil {
		err = registerService(installedExe())
	}
	if err == nil {
		err = writeUninstallEntry()
	}
	if err == nil {
		makeShortcut(startMenuLink())
		err = startService(serviceName)
	}
	if err == nil {
		err = update.WaitVersion(30*time.Second, to, serviceVersion)
	}
	if err == nil {
		deleteService(legacyService)
		return nil
	}

	// откат: всё как было до обновления
	deleteService(serviceName)
	deleteUninstallEntry()
	os.Remove(startMenuLink())
	os.RemoveAll(installDir())
	if _, e := os.Stat(legacyDataDir()); e != nil {
		os.Rename(filepath.Join(programData(), appName), legacyDataDir())
	}
	rbErr := update.Rollback(oldDir)
	startErr := startService(legacyService)
	f := update.Failed{From: from, To: to, Reason: "переезд на CrossWay: " + err.Error(), At: time.Now()}
	if e := errors.Join(rbErr, startErr); e != nil {
		f.Reason += "; откат: " + e.Error()
	}
	update.WriteFailed(legacyDataDir(), f)
	return err
}
