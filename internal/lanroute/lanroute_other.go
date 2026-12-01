//go:build !windows

package lanroute

// Set — вне Windows TUN не поддерживается, маршрутов нет.
func Set(name string, viaTun bool) error { return nil }
