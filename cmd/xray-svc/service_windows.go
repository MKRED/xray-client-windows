package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"

	"github.com/mkred/xray-client-windows/internal/api"
	"github.com/mkred/xray-client-windows/internal/ipc"
	"github.com/mkred/xray-client-windows/internal/update"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

// dataDir — %ProgramData%\XrayClient: настройки и логи службы.
func dataDir() string {
	base := os.Getenv("ProgramData")
	if base == "" {
		base = `C:\ProgramData`
	}
	return filepath.Join(base, "XrayClient")
}

func isElevated() bool { return windows.GetCurrentProcessToken().IsElevated() }

type handler struct{}

func (handler) Execute(_ []string, req <-chan svc.ChangeRequest, st chan<- svc.Status) (bool, uint32) {
	st <- svc.Status{State: svc.StartPending}
	stop := make(chan struct{})
	done := make(chan error, 1)
	go func() { done <- serve(stop, false) }()
	st <- svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}
	for {
		select {
		case err := <-done:
			if err != nil {
				return true, 1
			}
			return false, 0
		case r := <-req:
			switch r.Cmd {
			case svc.Interrogate:
				st <- r.CurrentStatus
			case svc.Stop, svc.Shutdown:
				st <- svc.Status{State: svc.StopPending}
				close(stop)
				select {
				case <-done:
				case <-time.After(20 * time.Second):
				}
				return false, 0
			}
		}
	}
}

func runService() error {
	is, err := svc.IsWindowsService()
	if err != nil {
		return err
	}
	if !is {
		return errors.New("это служба. Команды: xray-svc install | uninstall | debug")
	}
	return svc.Run(serviceName, handler{})
}

func install() error {
	if !isElevated() {
		return errors.New("нужны права администратора")
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	m, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	s, err := m.OpenService(serviceName)
	if err == nil {
		// уже есть — обновляем путь (например, после переноса папки)
		cfg, cerr := s.Config()
		if cerr == nil && cfg.BinaryPathName != `"`+exe+`"` {
			cfg.BinaryPathName = `"` + exe + `"`
			s.UpdateConfig(cfg)
		}
	} else {
		s, err = m.CreateService(serviceName, exe, mgr.Config{
			DisplayName: "Xray Client",
			Description: "VPN-ядро Xray: TUN и локальный прокси. Управляется из окна Xray Client.",
			StartType:   mgr.StartAutomatic,
		})
		if err != nil {
			return fmt.Errorf("создание службы: %w", err)
		}
		// перезапуск при падении: через 5 с, 5 с, 30 с
		s.SetRecoveryActions([]mgr.RecoveryAction{
			{Type: mgr.ServiceRestart, Delay: 5 * time.Second},
			{Type: mgr.ServiceRestart, Delay: 5 * time.Second},
			{Type: mgr.ServiceRestart, Delay: 30 * time.Second},
		}, 24*60*60)
	}
	defer s.Close()
	if st, err := s.Query(); err == nil && st.State == svc.Running {
		fmt.Println("служба уже работает")
		return nil
	}
	if err := s.Start(); err != nil {
		return fmt.Errorf("запуск службы: %w", err)
	}
	fmt.Println("служба установлена и запущена")
	return nil
}

func uninstall() error {
	m, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	s, err := m.OpenService(serviceName)
	if err != nil {
		return errors.New("служба не установлена")
	}
	defer s.Close()
	if st, err := s.Control(svc.Stop); err == nil {
		for i := 0; i < 40 && st.State != svc.Stopped; i++ {
			time.Sleep(500 * time.Millisecond)
			if st, err = s.Query(); err != nil {
				break
			}
		}
	}
	if err := s.Delete(); err != nil {
		return err
	}
	fmt.Println("служба удалена")
	return nil
}

// spawnRestart запускает отдельный процесс «xray-svc restart» из папки программы
// (там уже новая версия). Он переживает остановку службы и запускает её снова.
func spawnRestart() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	exe = filepath.Join(filepath.Dir(exe), "xray-svc.exe")
	cmd := exec.Command(exe, "restart")
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: windows.CREATE_NEW_PROCESS_GROUP | windows.DETACHED_PROCESS,
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

func restartService() error {
	time.Sleep(time.Second) // дать службе ответить окну
	if err := stopService(); err != nil {
		return err
	}
	return startService()
}

// restartAndVerify — перезапуск после обновления. Этот процесс уже новая версия: если
// новая служба не ответила своей версией за 30 секунд, возвращаем прежние файлы.
func restartAndVerify() error {
	err := restartService()
	exe, e := os.Executable()
	if e != nil {
		return errors.Join(err, e)
	}
	return update.Finish(dataDir(), filepath.Dir(exe), 30*time.Second, err, serviceVersion, stopService, startService)
}

func serviceVersion(ctx context.Context) (string, error) {
	cl := ipc.NewClient(ipc.DefaultAddr)
	defer cl.Close()
	var st api.Status
	err := cl.Call(ctx, "status", nil, &st)
	return st.Version, err
}

func openService() (*mgr.Mgr, *mgr.Service, error) {
	m, err := mgr.Connect()
	if err != nil {
		return nil, nil, err
	}
	s, err := m.OpenService(serviceName)
	if err != nil {
		m.Disconnect()
		return nil, nil, err
	}
	return m, s, nil
}

func stopService() error {
	m, s, err := openService()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	defer s.Close()
	if st, err := s.Control(svc.Stop); err == nil {
		for i := 0; i < 60 && st.State != svc.Stopped; i++ {
			time.Sleep(500 * time.Millisecond)
			if st, err = s.Query(); err != nil {
				break
			}
		}
	}
	return nil
}

func startService() error {
	m, s, err := openService()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	defer s.Close()
	var last error
	for i := 0; i < 10; i++ {
		if last = s.Start(); last == nil {
			return nil
		}
		time.Sleep(time.Second)
	}
	return last
}
