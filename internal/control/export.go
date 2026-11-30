package control

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/mkred/xray-client-windows/internal/logx"
)

// LogsZip — архив для разбора проблем: все файлы лога, настройки без секретов
// и версии. Логи уже замаскированы при записи.
type LogsZip struct {
	Name string `json:"name"`
	Data []byte `json:"data"` // в JSON — base64
}

func (c *Controller) ExportLogs() (*LogsZip, error) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	add := func(name string, r io.Reader) error {
		w, err := zw.Create(name)
		if err != nil {
			return err
		}
		_, err = io.Copy(w, r)
		return err
	}
	logs, _ := filepath.Glob(filepath.Join(filepath.Dir(c.logPath), "*.log"))
	for _, p := range logs {
		f, err := os.Open(p)
		if err != nil {
			continue
		}
		err = add("logs/"+filepath.Base(p), f)
		f.Close()
		if err != nil {
			return nil, err
		}
	}

	c.mu.Lock()
	s := c.s
	s.Subscriptions = append(s.Subscriptions[:0:0], c.s.Subscriptions...)
	s.Manual = append(s.Manual[:0:0], c.s.Manual...)
	var info strings.Builder
	fmt.Fprintf(&info, "служба %s\nXray-core 26.11.9\n%s/%s, %s\nсостояние %s %s\nсерверов в работе %d\n",
		c.Version, runtime.GOOS, runtime.GOARCH, runtime.Version(), c.state, c.err, len(c.usableLocked()))
	c.mu.Unlock()
	for i := range s.Subscriptions {
		s.Subscriptions[i].URL = logx.Mask(s.Subscriptions[i].URL)
	}
	for i := range s.Manual {
		s.Manual[i].Link = logx.Mask(s.Manual[i].Link)
	}
	raw, _ := json.MarshalIndent(s, "", "  ")
	if err := add("settings.json", bytes.NewReader(raw)); err != nil {
		return nil, err
	}
	if err := add("info.txt", strings.NewReader(info.String())); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return &LogsZip{Name: "xray-logs-" + time.Now().Format("2006-01-02-1504") + ".zip", Data: buf.Bytes()}, nil
}
