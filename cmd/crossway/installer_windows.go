//go:build windows

package main

// Всё, что связано с установщиком Windows (CrossWay-<версия>-windows-amd64.msi).
// Папку, службу, ярлык и запись в «Приложениях» ставит и убирает он сам; программа
// только запускает его для обновления и восстановления и открывает окно после него.

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/mkred/xray-client-windows/internal/update"
)

// upgradeCode — постоянный код продукта в установщике (installer/CrossWay.wxs).
// По нему Windows находит установленную версию при обновлении и восстановлении.
const upgradeCode = "{7235488A-CFFF-4AD7-A07F-0742CF23E31B}"

// moveLegacyData переносит настройки версий до 0.7 (%ProgramData%\XrayClient), если
// новой папки ещё нет.
func moveLegacyData() {
	if _, err := os.Stat(filepath.Join(programData(), appName)); err == nil {
		return
	}
	if _, err := os.Stat(legacyDataDir()); err != nil {
		return
	}
	os.Rename(legacyDataDir(), filepath.Join(programData(), appName))
}

// Служба при остановке просит окна закрыться: установщик меняет или удаляет файлы,
// а открытое окно держало бы CrossWay.exe. Событие общее для всех сеансов.
const quitEventName = `Global\CrossWay-quit`

// watchQuit ждёт просьбы службы закрыться и вызывает quit (каждый раз).
func watchQuit(quit func()) {
	name, _ := windows.UTF16PtrFromString(quitEventName)
	h, err := windows.CreateEvent(nil, 1, 0, name)
	if err != nil {
		slog.Warn("событие закрытия окна", "err", err)
		return
	}
	go func() {
		for {
			windows.WaitForSingleObject(h, windows.INFINITE)
			windows.ResetEvent(h)
			quit()
		}
	}()
}

// signalQuit просит открытые окна закрыться. true — окна были.
func signalQuit() bool {
	name, _ := windows.UTF16PtrFromString(quitEventName)
	h, err := windows.OpenEvent(windows.EVENT_MODIFY_STATE, false, name)
	if err != nil {
		return false
	}
	defer windows.CloseHandle(h)
	windows.SetEvent(h)
	return true
}

// runInstaller — служба ставит скачанное обновление: msiexec без окон. Установщик
// останавливает эту службу, меняет файлы и запускает новую, поэтому при успехе
// функция обычно не успевает вернуться. Вернулась — установка не прошла.
func runInstaller(msi string) error {
	// Окна закрываются заранее, чтобы установщик не застал CrossWay.exe занятым
	if signalQuit() {
		time.Sleep(1500 * time.Millisecond)
	}
	err := msiexec(msi)
	if err != nil {
		// служба осталась прежней, а окно уже закрыто: открыть его, чтобы показать ошибку
		go launchWindow()
	}
	return err
}

func msiexec(msi string) error {
	logPath := filepath.Join(dataDir(), "logs", "msi-update.log")
	cmd := exec.Command(filepath.Join(system32(), "msiexec.exe"), "/i", msi, "/qn", "/norestart", "/l*v", logPath)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	err := cmd.Run()
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		switch code := ee.ExitCode(); code {
		case 3010, 1641: // готово, нужна перезагрузка
			return nil
		case 1618:
			return errors.New("сейчас идёт другая установка, повторите позже")
		default:
			return fmt.Errorf("установщик Windows вернул код %d, подробности в %s", code, logPath)
		}
	}
	return err
}

func system32() string {
	if d, err := windows.GetSystemDirectory(); err == nil {
		return d
	}
	return `C:\Windows\System32`
}

// announce — служба только что запустилась. Если это первый запуск этой версии
// (после установки или обновления), открыть окно человеку. Если обновление
// не встало (запустилась прежняя версия), записать причину: окно её покажет.
func announce(dir string) {
	marker := filepath.Join(dir, "version")
	prev, _ := os.ReadFile(marker)
	os.WriteFile(marker, []byte(version), 0o644)
	open := strings.TrimSpace(string(prev)) != version
	if p := update.ReadPending(dir); p != nil {
		update.ClearPending(dir)
		open = true
		if p.To != version {
			update.WriteFailed(dir, update.Failed{From: p.From, To: p.To, At: time.Now(),
				Reason: `установщик не поставил новую версию, подробности в logs\msi-update.log`})
		}
	}
	if !open {
		return
	}
	go func() {
		// после загрузки Windows человек может ещё не войти: ждём сеанс до минуты
		var err error
		for i := 0; i < 30; i++ {
			if err = launchWindow(); err == nil {
				slog.Info("окно открыто после установки", "version", version)
				return
			}
			time.Sleep(2 * time.Second)
		}
		slog.Warn("окно после установки не открыто", "err", err)
	}()
}

// launchWindow запускает окно в сеансе человека, который сейчас за компьютером,
// от его имени (служба работает от имени системы).
func launchWindow() error {
	sess := windows.WTSGetActiveConsoleSessionId()
	if sess == 0xFFFFFFFF {
		return errors.New("никто не вошёл в Windows")
	}
	var tok windows.Token
	if err := windows.WTSQueryUserToken(sess, &tok); err != nil {
		return fmt.Errorf("сеанс %d: %w", sess, err)
	}
	defer tok.Close()
	var env *uint16
	if err := windows.CreateEnvironmentBlock(&env, tok, false); err == nil {
		defer windows.DestroyEnvironmentBlock(env)
	}
	exe := selfExe()
	cmdLine, _ := windows.UTF16PtrFromString(windows.EscapeArg(exe))
	dir, _ := windows.UTF16PtrFromString(filepath.Dir(exe))
	desktop, _ := windows.UTF16PtrFromString(`winsta0\default`)
	si := windows.StartupInfo{Desktop: desktop}
	si.Cb = uint32(unsafe.Sizeof(si))
	var pi windows.ProcessInformation
	if err := windows.CreateProcessAsUser(tok, nil, cmdLine, nil, nil, false,
		windows.CREATE_UNICODE_ENVIRONMENT, env, dir, &si, &pi); err != nil {
		return err
	}
	windows.CloseHandle(pi.Thread)
	windows.CloseHandle(pi.Process)
	return nil
}

var procMsiEnumRelatedProducts = windows.NewLazySystemDLL("msi.dll").NewProc("MsiEnumRelatedProductsW")

// productCode — код установленного CrossWay или "", если его ставили не установщиком.
func productCode() string {
	uc, _ := windows.UTF16PtrFromString(upgradeCode)
	buf := make([]uint16, 39)
	if r, _, _ := procMsiEnumRelatedProducts.Call(uintptr(unsafe.Pointer(uc)), 0, 0, uintptr(unsafe.Pointer(&buf[0]))); r != 0 {
		return ""
	}
	return windows.UTF16ToString(buf)
}

// repair — служба пропала или не запускается: установщик Windows восстанавливает её
// (свой запрос прав администратора) и запускает. Файлы той же версии не трогает.
func repair() error {
	code := productCode()
	if code == "" {
		return errors.New("CrossWay не найден среди установленных программ: скачайте установщик .msi со страницы релизов")
	}
	if err := shellRun(filepath.Join(system32(), "msiexec.exe"), "/fomus "+code+" /qb"); err != nil {
		return err
	}
	return waitServiceUp(30 * time.Second)
}

type shellExecuteInfo struct {
	cbSize       uint32
	fMask        uint32
	hwnd         windows.Handle
	lpVerb       *uint16
	lpFile       *uint16
	lpParameters *uint16
	lpDirectory  *uint16
	nShow        int32
	hInstApp     windows.Handle
	lpIDList     uintptr
	lpClass      *uint16
	hkeyClass    windows.Handle
	dwHotKey     uint32
	hIconOrMon   windows.Handle
	hProcess     windows.Handle
}

var procShellExecuteEx = windows.NewLazySystemDLL("shell32.dll").NewProc("ShellExecuteExW")

// shellRun запускает программу как из проводника (msiexec сам спросит права
// администратора) и ждёт её конца.
func shellRun(file, params string) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED|windows.COINIT_DISABLE_OLE1DDE)
	defer windows.CoUninitialize()
	f, _ := windows.UTF16PtrFromString(file)
	p, _ := windows.UTF16PtrFromString(params)
	info := shellExecuteInfo{fMask: 0x40 | 0x100, lpFile: f, lpParameters: p, nShow: windows.SW_SHOWNORMAL} // NOCLOSEPROCESS | NOASYNC
	info.cbSize = uint32(unsafe.Sizeof(info))
	if r, _, err := procShellExecuteEx.Call(uintptr(unsafe.Pointer(&info))); r == 0 {
		return err
	}
	if info.hProcess == 0 {
		return errors.New("установщик не запустился")
	}
	defer windows.CloseHandle(info.hProcess)
	windows.WaitForSingleObject(info.hProcess, windows.INFINITE)
	var code uint32
	windows.GetExitCodeProcess(info.hProcess, &code)
	switch code {
	case 0, 3010, 1641:
		return nil
	case 1602:
		return errors.New("отменено")
	}
	return fmt.Errorf("установщик Windows вернул код %d", code)
}
