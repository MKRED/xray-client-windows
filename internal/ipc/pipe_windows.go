package ipc

import (
	"context"
	"net"

	"github.com/Microsoft/go-winio"
)

// DefaultAddr — именованный канал службы.
const DefaultAddr = `\\.\pipe\xray-client`

// Listen открывает канал: полный доступ у SYSTEM и администраторов,
// чтение и запись — у пользователя, вошедшего в систему интерактивно.
func Listen(addr string) (net.Listener, error) {
	return winio.ListenPipe(addr, &winio.PipeConfig{
		SecurityDescriptor: "D:P(A;;GA;;;SY)(A;;GA;;;BA)(A;;GRGW;;;IU)",
		MessageMode:        false,
		InputBufferSize:    64 << 10,
		OutputBufferSize:   64 << 10,
	})
}

func dial(ctx context.Context, addr string) (net.Conn, error) {
	return winio.DialPipeContext(ctx, addr)
}
