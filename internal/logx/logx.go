// Package logx — общий лог службы, ядра и интерфейса: один файл с ротацией,
// секреты маскируются до записи.
package logx

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	xlog "github.com/xtls/xray-core/common/log"
)

const (
	maxSize  = 5 << 20 // 5 МБ на файл
	maxFiles = 5       // app.log + app.1.log … app.4.log
)

var (
	reLink = regexp.MustCompile(`(?i)\b(vless|vmess|trojan|ss|hy2|hysteria2|xray-json)://\S+`)
	reUUID = regexp.MustCompile(`(?i)\b[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\b`)
	reURL  = regexp.MustCompile(`(?i)\bhttps?://[^\s/]+/\S*`)
)

// Mask убирает из строки ссылки на серверы, UUID и пути в URL (в ссылках подписок там токены).
func Mask(s string) string {
	s = reLink.ReplaceAllString(s, "$1://***")
	s = reUUID.ReplaceAllString(s, "***")
	s = reURL.ReplaceAllStringFunc(s, func(u string) string {
		i := strings.Index(u[8:], "/") + 8
		return u[:i] + "/***"
	})
	return s
}

// Rotator — файл, который при превышении maxSize сдвигает app.log → app.1.log и т. д.
type Rotator struct {
	mu   sync.Mutex
	path string
	f    *os.File
	size int64
}

func OpenRotator(path string) (*Rotator, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	r := &Rotator{path: path}
	return r, r.open()
}

func (r *Rotator) open() error {
	f, err := os.OpenFile(r.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	st, _ := f.Stat()
	r.f, r.size = f, st.Size()
	return nil
}

func (r *Rotator) numbered(i int) string {
	ext := filepath.Ext(r.path)
	return fmt.Sprintf("%s.%d%s", strings.TrimSuffix(r.path, ext), i, ext)
}

func (r *Rotator) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.size+int64(len(p)) > maxSize {
		r.f.Close()
		os.Remove(r.numbered(maxFiles - 1))
		for i := maxFiles - 2; i >= 1; i-- {
			os.Rename(r.numbered(i), r.numbered(i+1))
		}
		os.Rename(r.path, r.numbered(1))
		if err := r.open(); err != nil {
			return 0, err
		}
	}
	n, err := r.f.Write(p)
	r.size += int64(n)
	return n, err
}

func (r *Rotator) Close() error { return r.f.Close() }

// handler пишет строки «время уровень источник текст ключ=значение».
type handler struct {
	mu    *sync.Mutex
	w     io.Writer
	level slog.Leveler
	attrs []slog.Attr
}

func (h *handler) Enabled(_ context.Context, l slog.Level) bool { return l >= h.level.Level() }

func (h *handler) Handle(_ context.Context, r slog.Record) error {
	var b strings.Builder
	b.WriteString(r.Time.Format("2006-01-02 15:04:05.000"))
	b.WriteByte(' ')
	b.WriteString(fmt.Sprintf("%-5s", r.Level.String()))
	src := "svc"
	var rest strings.Builder
	add := func(a slog.Attr) {
		if a.Key == "src" {
			src = a.Value.String()
			return
		}
		fmt.Fprintf(&rest, " %s=%v", a.Key, a.Value.Any())
	}
	for _, a := range h.attrs {
		add(a)
	}
	r.Attrs(func(a slog.Attr) bool { add(a); return true })
	fmt.Fprintf(&b, " %-4s %s%s\n", src, r.Message, rest.String())
	h.mu.Lock()
	defer h.mu.Unlock()
	_, err := io.WriteString(h.w, Mask(b.String()))
	return err
}

func (h *handler) WithAttrs(as []slog.Attr) slog.Handler {
	c := *h
	c.attrs = append(append([]slog.Attr{}, h.attrs...), as...)
	return &c
}

func (h *handler) WithGroup(string) slog.Handler { return h }

// Setup открывает лог-файл и делает его логом по умолчанию. Пишет и в консоль, если console не nil.
func Setup(path string, verbose bool, console io.Writer) (*Rotator, error) {
	rot, err := OpenRotator(path)
	if err != nil {
		return nil, err
	}
	var w io.Writer = rot
	if console != nil {
		w = io.MultiWriter(rot, console)
	}
	SetVerbose(verbose)
	slog.SetDefault(slog.New(&handler{mu: &sync.Mutex{}, w: w, level: &level}))
	return rot, nil
}

var level slog.LevelVar

// SetVerbose включает подробный лог (каждое соединение ядра) без перезапуска.
func SetVerbose(v bool) {
	if v {
		level.Set(slog.LevelDebug)
	} else {
		level.Set(slog.LevelInfo)
	}
}

// CaptureXray направляет лог ядра в тот же файл с источником core.
// Вызывать после запуска ядра: оно ставит свой обработчик при старте.
func CaptureXray() {
	xlog.RegisterHandler(xrayHandler{slog.Default().With("src", "core")})
}

type xrayHandler struct{ l *slog.Logger }

// noisy — ошибки ядра, которые не означают проблему. Например, системные
// соединения Windows (DNS, широковещательные), для которых нельзя определить
// процесс: они идут напрямую и на работу не влияют.
var noisy = []string{
	"Unables to find local process name",
	"Unable to find local process name",
}

func xrayLevel(m xlog.Message) slog.Level {
	// Info ядра пишет строку на каждое соединение — в обычном логе это шум, только в подробном
	g, ok := m.(*xlog.GeneralMessage)
	if !ok {
		return slog.LevelDebug
	}
	switch g.Severity {
	case xlog.Severity_Error:
		s := m.String()
		for _, n := range noisy {
			if strings.Contains(s, n) {
				return slog.LevelDebug
			}
		}
		return slog.LevelError
	case xlog.Severity_Warning:
		return slog.LevelWarn
	}
	return slog.LevelDebug
}

// Severity — до какого уровня ядру вообще собирать сообщения. Без подробного лога
// строки о каждом соединении (Info/Debug) не нужны, и ядро их даже не формирует.
// Уровень читается на каждое сообщение, поэтому переключатель «Подробный лог»
// действует сразу, без перезапуска ядра.
func (h xrayHandler) Severity() xlog.Severity {
	if level.Level() <= slog.LevelDebug {
		return xlog.Severity_Debug
	}
	return xlog.Severity_Warning
}

func (h xrayHandler) Handle(m xlog.Message) {
	h.l.Log(context.Background(), xrayLevel(m), m.String())
}

// Since — короткая длительность для логов: 1.2s, 340ms.
func Since(t time.Time) string { return time.Since(t).Round(time.Millisecond).String() }
