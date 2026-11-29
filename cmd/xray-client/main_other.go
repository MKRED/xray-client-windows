//go:build !windows

// Окно собирается только для Windows; здесь заглушка, чтобы go build ./... и
// тесты проходили на Linux.
package main

import (
	"fmt"
	"os"
)

func main() {
	fmt.Println("xray-client работает только в Windows")
	os.Exit(1)
}
