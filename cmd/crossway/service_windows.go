//go:build windows

package main

import (
	"context"
	"errors"
	"time"

	"github.com/mkred/xray-client-windows/internal/api"
	"github.com/mkred/xray-client-windows/internal/ipc"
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
				// Останавливает установщик (обновление, удаление) или человек: окна
				// закрываются, чтобы не держать CrossWay.exe. При выключении не нужно.
				if r.Cmd == svc.Stop && signalQuit() {
					time.Sleep(1500 * time.Millisecond)
				}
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

// setRecovery: служба перезапускается при падении через 5 с, 5 с, 30 с.
func setRecovery() {
	m, s, err := openService(serviceName)
	if err != nil {
		return
	}
	defer m.Disconnect()
	defer s.Close()
	s.SetRecoveryActions([]mgr.RecoveryAction{
		{Type: mgr.ServiceRestart, Delay: 5 * time.Second},
		{Type: mgr.ServiceRestart, Delay: 5 * time.Second},
		{Type: mgr.ServiceRestart, Delay: 30 * time.Second},
	}, 24*60*60)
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
