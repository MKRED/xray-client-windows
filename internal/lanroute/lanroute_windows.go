package lanroute

import (
	"crypto/md5"
	"errors"
	"fmt"
	"net/netip"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.zx2c4.com/wireguard/windows/tunnel/winipcfg"

	"github.com/mkred/xray-client-windows/internal/xconf"
)

// Set — частные сети идут в TUN адаптера name (viaTun) или мимо него. Повторный вызов
// с тем же значением ничего не меняет.
func Set(name string, viaTun bool) error {
	// Ядро выводит GUID адаптера Wintun из имени так же (proxy/tun/tun_windows.go)
	id := md5.Sum([]byte(name))
	luid, err := winipcfg.LUIDFromGUID((*windows.GUID)(unsafe.Pointer(&id[0])))
	if err != nil {
		return fmt.Errorf("адаптер %s не найден: %w", name, err)
	}
	var errs []error
	for _, n := range xconf.LanNets {
		p := netip.MustParsePrefix(n)
		if viaTun {
			// Метрика 0, как у маршрутов ядра на TUN
			err = luid.AddRoute(p, netip.IPv4Unspecified(), 0)
			if errors.Is(err, windows.ERROR_OBJECT_ALREADY_EXISTS) {
				err = nil
			}
		} else {
			err = luid.DeleteRoute(p, netip.IPv4Unspecified())
			if errors.Is(err, windows.ERROR_NOT_FOUND) {
				err = nil
			}
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", n, err))
		}
	}
	return errors.Join(errs...)
}
