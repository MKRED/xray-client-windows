//go:build !windows

package ipc

import (
	"context"
	"net"
	"os"
	"path/filepath"
)

// DefaultAddr — unix-сокет вместо именованного канала (для разработки и тестов).
var DefaultAddr = filepath.Join(os.TempDir(), "xray-client.sock")

// Listen открывает unix-сокет, убирая старый файл.
func Listen(addr string) (net.Listener, error) {
	os.Remove(addr)
	return net.Listen("unix", addr)
}

func dial(ctx context.Context, addr string) (net.Conn, error) {
	var d net.Dialer
	return d.DialContext(ctx, "unix", addr)
}
