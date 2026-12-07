//go:build windows

package main

import (
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// shellExecuteInfo — SHELLEXECUTEINFOW.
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

const (
	seeMaskNoCloseProcess = 0x00000040
	seeMaskNoAsync        = 0x00000100
	errorCancelled        = 1223
)

var procShellExecuteEx = windows.NewLazySystemDLL("shell32.dll").NewProc("ShellExecuteExW")

// runElevated запускает этот exe с правами администратора — обычный запрос UAC от имени
// CrossWay — и ждёт, пока он закончит.
func runElevated(args ...string) error {
	// ShellExecuteEx просит COM в своём потоке
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED|windows.COINIT_DISABLE_OLE1DDE)
	defer windows.CoUninitialize()
	q := make([]string, len(args))
	for i, a := range args {
		q[i] = windows.EscapeArg(a)
	}
	verb, _ := windows.UTF16PtrFromString("runas")
	file, _ := windows.UTF16PtrFromString(selfExe())
	params, _ := windows.UTF16PtrFromString(strings.Join(q, " "))
	info := shellExecuteInfo{
		fMask:        seeMaskNoCloseProcess | seeMaskNoAsync,
		lpVerb:       verb,
		lpFile:       file,
		lpParameters: params,
		nShow:        windows.SW_SHOWNORMAL,
	}
	info.cbSize = uint32(unsafe.Sizeof(info))
	if r, _, err := procShellExecuteEx.Call(uintptr(unsafe.Pointer(&info))); r == 0 {
		if errors.Is(err, windows.Errno(errorCancelled)) {
			return errors.New("отменено: Windows не дала прав администратора")
		}
		return fmt.Errorf("запрос прав администратора: %w", err)
	}
	if info.hProcess == 0 {
		return errors.New("не удалось запустить")
	}
	defer windows.CloseHandle(info.hProcess)
	windows.WaitForSingleObject(info.hProcess, windows.INFINITE)
	var code uint32
	if err := windows.GetExitCodeProcess(info.hProcess, &code); err != nil {
		return err
	}
	if code != 0 {
		return fmt.Errorf("не получилось (код %d)", code)
	}
	return nil
}

// Окно в трее закрывается по событию: так удаление просит его выйти, не закрывая силой.
const quitEventName = `Local\CrossWay-quit`

// watchQuit ждёт события и вызывает quit.
func watchQuit(quit func()) {
	name, _ := windows.UTF16PtrFromString(quitEventName)
	h, err := windows.CreateEvent(nil, 1, 0, name)
	if err != nil {
		return
	}
	go func() {
		windows.WaitForSingleObject(h, windows.INFINITE)
		quit()
	}()
}

// askTrayQuit просит окно в трее закрыться. true — оно было.
func askTrayQuit() bool {
	name, _ := windows.UTF16PtrFromString(quitEventName)
	h, err := windows.OpenEvent(windows.EVENT_MODIFY_STATE, false, name)
	if err != nil {
		return false
	}
	defer windows.CloseHandle(h)
	windows.SetEvent(h)
	return true
}

// runningIn — запущен ли сейчас какой-то exe из папки dir (окно прежней версии).
func runningIn(dir string) bool {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return false
	}
	defer windows.CloseHandle(snap)
	var e windows.ProcessEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	for err = windows.Process32First(snap, &e); err == nil; err = windows.Process32Next(snap, &e) {
		if p := processPath(e.ProcessID); p != "" && samePath(filepath.Dir(p), dir) && !strings.HasSuffix(strings.ToLower(p), "xray-svc.exe") {
			return true
		}
	}
	return false
}
