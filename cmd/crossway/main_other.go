//go:build !windows

// CrossWay собирается только для Windows; здесь заглушка, чтобы go build ./... и
// тесты проходили на Linux.
package main

import (
	"fmt"
	"os"
)

func main() {
	fmt.Println("CrossWay работает только в Windows")
	os.Exit(1)
}
