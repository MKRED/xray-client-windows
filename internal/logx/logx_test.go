package logx

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMask(t *testing.T) {
	in := "add vless://11111111-2222-3333-4444-555555555555@h:443?pbk=x#n sub https://sub.example.com/api/v1/client/TOKEN123?flag=1 id 11111111-2222-3333-4444-555555555555"
	out := Mask(in)
	for _, bad := range []string{"TOKEN123", "555555555555", "pbk=x"} {
		if strings.Contains(out, bad) {
			t.Fatalf("leak %q in %q", bad, out)
		}
	}
	if !strings.Contains(out, "https://sub.example.com/***") || !strings.Contains(out, "vless://***") {
		t.Fatal(out)
	}
}

func TestRotate(t *testing.T) {
	dir := t.TempDir()
	r, err := OpenRotator(filepath.Join(dir, "app.log"))
	if err != nil {
		t.Fatal(err)
	}
	chunk := []byte(strings.Repeat("x", 1<<20))
	for i := 0; i < 30; i++ {
		r.Write(chunk)
	}
	r.Close()
	files, _ := os.ReadDir(dir)
	if len(files) != maxFiles {
		t.Fatalf("files %d", len(files))
	}
}
