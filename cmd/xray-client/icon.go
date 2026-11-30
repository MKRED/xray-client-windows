//go:build windows

package main

import _ "embed"

// Значок в трее — та же иконка «Два пути», что у окна и exe: зелёная при подключении,
// серая без него. В .ico лежат кадры 16–48 px, Windows берёт нужный под масштаб экрана.
// Исходники: res/appicon.svg и res/tray-off.svg.
var (
	//go:embed res/tray-on.ico
	trayOn []byte
	//go:embed res/tray-off.ico
	trayOff []byte
)

func trayIcon(on bool) []byte {
	if on {
		return trayOn
	}
	return trayOff
}
