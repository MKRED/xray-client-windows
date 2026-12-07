//go:build windows

package main

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/mkred/xray-client-windows/internal/api"
	"github.com/mkred/xray-client-windows/internal/ipc"
	"github.com/mkred/xray-client-windows/internal/update"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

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

// runService — запуск диспетчером служб.
func runService() error { return svc.Run(serviceName, handler{}) }

// spawnRestart запускает отдельный процесс «CrossWay.exe restart» из папки программы
// (там уже новая версия). Он переживает остановку службы и запускает её снова.
func spawnRestart() error {
	cmd := exec.Command(filepath.Join(filepath.Dir(selfExe()), exeName), "restart")
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: windows.CREATE_NEW_PROCESS_GROUP | windows.DETACHED_PROCESS,
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

// restartAndVerify — перезапуск после обновления. Этот процесс уже новая версия: если
// новая служба не ответила своей версией за 30 секунд, возвращаем прежние файлы.
func restartAndVerify() error {
	time.Sleep(time.Second) // дать службе ответить окну
	err := stopService(serviceName)
	if err == nil {
		err = startService(serviceName)
	}
	return update.Finish(dataDir(), filepath.Dir(selfExe()), 30*time.Second, err, serviceVersion,
		func() error { return stopService(serviceName) }, func() error { return startService(serviceName) })
}

func serviceVersion(ctx context.Context) (string, error) {
	cl := ipc.NewClient(ipc.DefaultAddr)
	defer cl.Close()
	var st api.Status
	err := cl.Call(ctx, "status", nil, &st)
	return st.Version, err
}

func openService(name string) (*mgr.Mgr, *mgr.Service, error) {
	m, err := mgr.Connect()
	if err != nil {
		return nil, nil, err
	}
	s, err := m.OpenService(name)
	if err != nil {
		m.Disconnect()
		return nil, nil, err
	}
	return m, s, nil
}

func serviceExists(name string) bool {
	m, s, err := openService(name)
	if err != nil {
		return false
	}
	s.Close()
	m.Disconnect()
	return true
}

// servicePath — путь exe службы (без кавычек) или "".
func servicePath(name string) string {
	m, s, err := openService(name)
	if err != nil {
		return ""
	}
	defer m.Disconnect()
	defer s.Close()
	cfg, err := s.Config()
	if err != nil {
		return ""
	}
	p := cfg.BinaryPathName
	if len(p) > 1 && p[0] == '"' {
		if i := strings.IndexByte(p[1:], '"'); i >= 0 {
			return p[1 : i+1]
		}
	}
	return p
}

func stopService(name string) error {
	m, s, err := openService(name)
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

func startService(name string) error {
	m, s, err := openService(name)
	if err != nil {
		return err
	}
	defer m.Disconnect()
	defer s.Close()
	if st, err := s.Query(); err == nil && st.State == svc.Running {
		return nil
	}
	var last error
	for i := 0; i < 10; i++ {
		if last = s.Start(); last == nil {
			return nil
		}
		time.Sleep(time.Second)
	}
	return last
}

// deleteService останавливает и удаляет службу. Нет такой — не ошибка.
func deleteService(name string) error {
	m, s, err := openService(name)
	if err != nil {
		return nil
	}
	defer m.Disconnect()
	defer s.Close()
	stopService(name)
	if err := s.Delete(); err != nil {
		return fmt.Errorf("удаление службы %s: %w", name, err)
	}
	// SCM удаляет службу, когда закрыты все её дескрипторы: ждём, чтобы имя освободилось
	s.Close()
	for i := 0; i < 20; i++ {
		if !serviceExists(name) {
			break
		}
		time.Sleep(250 * time.Millisecond)
	}
	return nil
}

// registerService создаёт службу CrossWay для exe (или обновляет путь) с автозапуском
// и перезапуском при падении. Не запускает.
func registerService(exe string) error {
	m, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	bin := `"` + exe + `"`
	if s, err := m.OpenService(serviceName); err == nil {
		cfg, err := s.Config()
		if err == nil {
			defer s.Close()
			if cfg.BinaryPathName != bin {
				cfg.BinaryPathName = bin
				return s.UpdateConfig(cfg)
			}
			return nil
		}
		// Служба есть, а её настроек нет: так бывает, когда антивирус откатил запись
		// в реестре. Удаляем и создаём заново.
		derr := s.Delete()
		s.Close()
		if derr != nil {
			return fmt.Errorf("служба %s повреждена (%v), удалить не вышло: %w. Перезагрузите компьютер и повторите", serviceName, err, derr)
		}
		for i := 0; i < 20 && serviceExists(serviceName); i++ {
			time.Sleep(250 * time.Millisecond)
		}
		if serviceExists(serviceName) {
			return fmt.Errorf("служба %s повреждена (%v) и удалится после перезагрузки. Перезагрузите компьютер и повторите", serviceName, err)
		}
	}
	s, err := m.CreateService(serviceName, exe, mgr.Config{
		DisplayName: appName,
		Description: "VPN CrossWay: ядро Xray, TUN и локальный прокси. Управляется из окна CrossWay.",
		StartType:   mgr.StartAutomatic,
	})
	if err != nil {
		return fmt.Errorf("создание службы: %w", err)
	}
	defer s.Close()
	// перезапуск при падении: через 5 с, 5 с, 30 с
	s.SetRecoveryActions([]mgr.RecoveryAction{
		{Type: mgr.ServiceRestart, Delay: 5 * time.Second},
		{Type: mgr.ServiceRestart, Delay: 5 * time.Second},
		{Type: mgr.ServiceRestart, Delay: 30 * time.Second},
	}, 24*60*60)
	return nil
}

// waitServiceUp ждёт, пока служба ответит по каналу.
func waitServiceUp(wait time.Duration) error {
	end := time.Now().Add(wait)
	for {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_, err := serviceVersion(ctx)
		cancel()
		if err == nil {
			return nil
		}
		if time.Now().After(end) {
			return errors.New("служба не ответила за " + wait.String())
		}
		time.Sleep(500 * time.Millisecond)
	}
}
