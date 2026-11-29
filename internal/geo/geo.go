// Package geo скачивает базы для обхода российских сайтов из релиза rules Android-версии
// (его раз в сутки обновляет CI из runetfreedom/russia-v2ray-rules-dat).
package geo

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/mkred/xray-client-windows/internal/xconf"
)

// BaseURL — откуда качать файлы (для тестов меняется).
var BaseURL = "https://github.com/MKRED/xray-client/releases/download/rules/"

// MaxAge — через сколько базы считаются устаревшими, как isStale в Android-версии.
const MaxAge = 3 * 24 * time.Hour

var files = []string{xconf.GeoIPFile, xconf.GeoSiteFile}

// Have — оба файла на месте.
func Have(dir string) bool {
	for _, f := range files {
		if st, err := os.Stat(filepath.Join(dir, f)); err != nil || st.Size() == 0 {
			return false
		}
	}
	return true
}

// Update скачивает оба файла в dir. Сначала оба во временные, чтобы не остаться с половиной баз.
func Update(ctx context.Context, dir string) error {
	start := time.Now()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	var tmps []string
	defer func() {
		for _, t := range tmps {
			os.Remove(t)
		}
	}()
	for _, f := range files {
		tmp := filepath.Join(dir, f+".tmp")
		tmps = append(tmps, tmp)
		if err := download(ctx, BaseURL+f, tmp); err != nil {
			return fmt.Errorf("%s: %w", f, err)
		}
	}
	for i, f := range files {
		if err := os.Rename(tmps[i], filepath.Join(dir, f)); err != nil {
			return err
		}
	}
	slog.Info("базы российских сайтов обновлены", "took", time.Since(start).Round(time.Millisecond))
	return nil
}

func download(ctx context.Context, url, dst string) error {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	n, err := io.Copy(out, io.LimitReader(resp.Body, 64<<20))
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	if n < 1000 {
		return fmt.Errorf("файл подозрительно мал (%d байт)", n)
	}
	return nil
}
