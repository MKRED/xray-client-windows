package logx

import (
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	xlog "github.com/xtls/xray-core/common/log"
)

func TestMask(t *testing.T) {
	in := "add xray-json://privateplan#test hy2://secret1@host hysteria2://secret2@host vless://11111111-2222-3333-4444-555555555555@h:443?pbk=x#n sub https://sub.example.com/api/v1/client/TOKEN123?flag=1 id 11111111-2222-3333-4444-555555555555"
	out := Mask(in)
	for _, bad := range []string{"privateplan", "secret1", "secret2", "TOKEN123", "555555555555", "pbk=x"} {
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

func TestXrayLevel(t *testing.T) {
	msg := func(sev xlog.Severity, text string) xlog.Message {
		return &xlog.GeneralMessage{Severity: sev, Content: text}
	}
	cases := []struct {
		m    xlog.Message
		want slog.Level
	}{
		{msg(xlog.Severity_Error, "app/router: Unables to find local process name: common/net: not found"), slog.LevelDebug},
		{msg(xlog.Severity_Error, "failed to dial"), slog.LevelError},
		{msg(xlog.Severity_Warning, "deprecated"), slog.LevelWarn},
		{msg(xlog.Severity_Info, "accepted"), slog.LevelDebug},
	}
	for _, c := range cases {
		if got := xrayLevel(c.m); got != c.want {
			t.Errorf("%s: got %v, want %v", c.m, got, c.want)
		}
	}
}

// «Подробный лог» включается у ядра без перезапуска: уровень спрашивается у нашего обработчика.
func TestXraySeverityFollowsVerbose(t *testing.T) {
	defer SetVerbose(false)
	CaptureXray()
	SetVerbose(false)
	if s := xlog.GetSeverity(); s != xlog.Severity_Warning {
		t.Fatal(s)
	}
	SetVerbose(true)
	if s := xlog.GetSeverity(); s != xlog.Severity_Debug {
		t.Fatal(s)
	}
}
