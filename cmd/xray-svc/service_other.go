//go:build !windows

package main

import (
	"errors"
	"os"
	"path/filepath"
)

func dataDir() string  { return filepath.Join(os.TempDir(), "xray-client") }
func isElevated() bool { return os.Geteuid() == 0 }
func runService() error {
	return errors.New("служба есть только в Windows, используйте debug")
}
func install() error   { return errors.New("только Windows") }
func uninstall() error { return errors.New("только Windows") }

func spawnRestart() error     { return errors.New("только Windows") }
func restartAndVerify() error { return errors.New("только Windows") }
