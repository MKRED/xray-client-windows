//go:build windows

package main

import (
	"bytes"
	_ "embed"
	"os"
	"path/filepath"
)

// Драйвер TUN от WireGuard (wintun.net). CI кладёт его в res/ перед сборкой; Xray ищет
// wintun.dll только рядом с exe или в System32, поэтому служба выкладывает его рядом с собой.
//
//go:embed res/wintun.dll
var wintunDLL []byte

// ensureWintun пишет wintun.dll в dir, если его там нет или он отличается.
// Загруженный файл Windows не даёт перезаписать, но даёт переименовать.
func ensureWintun(dir string) error {
	p := filepath.Join(dir, "wintun.dll")
	if cur, err := os.ReadFile(p); err == nil && bytes.Equal(cur, wintunDLL) {
		return nil
	}
	tmp := p + ".new"
	if err := os.WriteFile(tmp, wintunDLL, 0o644); err != nil {
		return err
	}
	if _, err := os.Stat(p); err == nil {
		os.Remove(p + ".old")
		if err := os.Rename(p, p+".old"); err != nil {
			os.Remove(tmp)
			return err
		}
	}
	return os.Rename(tmp, p)
}
