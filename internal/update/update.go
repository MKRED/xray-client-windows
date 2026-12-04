// Package update — обновление программы из релизов GitHub: поиск новой версии,
// скачивание архива, проверка sha256 по checksums.txt и подмена файлов.
package update

import (
	"archive/zip"
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// DefaultAPI — список релизов репозитория (включая пре-релизы).
const DefaultAPI = "https://api.github.com/repos/MKRED/xray-client-windows/releases?per_page=20"

// Release — найденная новая версия.
type Release struct {
	Version string // без «v»
	Notes   string
	Page    string
	ZipURL  string
	ZipName string
	SumsURL string
}

// AssetName — имя архива программы для версии.
func AssetName(version string) string {
	return "xray-client-" + version + "-windows-amd64.zip"
}

// Dial — как служба выходит в сеть за обновлениями: напрямую или через VPN (задаёт
// служба). nil — обычное соединение.
var Dial func(ctx context.Context, network, addr string) (net.Conn, error)

var client = &http.Client{Timeout: 5 * time.Minute, Transport: &http.Transport{
	Proxy: http.ProxyFromEnvironment,
	DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
		if d := Dial; d != nil {
			return d(ctx, network, addr)
		}
		return (&net.Dialer{Timeout: 30 * time.Second}).DialContext(ctx, network, addr)
	},
	TLSHandshakeTimeout: 30 * time.Second,
	IdleConnTimeout:     30 * time.Second,
}}

// Latest возвращает самую новую версию новее current или nil, если обновлений нет.
// Сборки для разработки (0.0.0-…) не обновляются.
func Latest(ctx context.Context, api, current string) (*Release, error) {
	if _, ok := parse(current); !ok {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, api, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "xray-client-windows")
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("проверка обновлений: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("проверка обновлений: HTTP %d", resp.StatusCode)
	}
	var list []struct {
		Tag    string `json:"tag_name"`
		Body   string `json:"body"`
		Page   string `json:"html_url"`
		Draft  bool   `json:"draft"`
		Assets []struct {
			Name string `json:"name"`
			URL  string `json:"browser_download_url"`
		} `json:"assets"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&list); err != nil {
		return nil, fmt.Errorf("проверка обновлений: %w", err)
	}
	var best *Release
	for _, r := range list {
		v := strings.TrimPrefix(r.Tag, "v")
		if r.Draft || !Newer(v, current) || (best != nil && !Newer(v, best.Version)) {
			continue
		}
		rel := &Release{Version: v, Notes: r.Body, Page: r.Page, ZipName: AssetName(v)}
		for _, a := range r.Assets {
			switch a.Name {
			case rel.ZipName:
				rel.ZipURL = a.URL
			case "checksums.txt":
				rel.SumsURL = a.URL
			}
		}
		if rel.ZipURL != "" && rel.SumsURL != "" {
			best = rel
		}
	}
	return best, nil
}

// Newer — версия a новее b (формат 1.2.3).
func Newer(a, b string) bool {
	x, ok1 := parse(a)
	y, ok2 := parse(b)
	if !ok1 || !ok2 {
		return false
	}
	for i := range x {
		if x[i] != y[i] {
			return x[i] > y[i]
		}
	}
	return false
}

func parse(v string) ([3]int, bool) {
	var out [3]int
	parts := strings.Split(v, ".")
	if len(parts) != 3 {
		return out, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return out, false
		}
		out[i] = n
	}
	return out, true
}

// Progress получает этапы и долю скачанного архива (0–100).
type Progress func(stage string, percent int)

// Download скачивает архив, сверяет sha256 с checksums.txt и распаковывает
// в dir/<версия>. Возвращает папку с файлами программы.
func Download(ctx context.Context, r *Release, dir string, progress Progress) (string, error) {
	if progress == nil {
		progress = func(string, int) {}
	}
	progress("download", 0)
	sums, err := fetch(ctx, r.SumsURL, 64<<10, nil)
	if err != nil {
		return "", fmt.Errorf("checksums.txt: %w", err)
	}
	want := ""
	sc := bufio.NewScanner(strings.NewReader(string(sums)))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) == 2 && strings.TrimPrefix(f[1], "*") == r.ZipName {
			want = strings.ToLower(f[0])
		}
	}
	if want == "" {
		return "", fmt.Errorf("в checksums.txt нет %s", r.ZipName)
	}
	data, err := fetch(ctx, r.ZipURL, 200<<20, func(p int) { progress("download", p) })
	if err != nil {
		return "", fmt.Errorf("архив: %w", err)
	}
	progress("verify", 100)
	got := sha256.Sum256(data)
	if hex.EncodeToString(got[:]) != want {
		return "", errors.New("контрольная сумма архива не совпала, обновление отменено")
	}
	out := filepath.Join(dir, r.Version)
	os.RemoveAll(out)
	if err := unzip(data, out); err != nil {
		os.RemoveAll(out)
		return "", err
	}
	return out, nil
}

func fetch(ctx context.Context, url string, limit int64, onPercent func(int)) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "xray-client-windows")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	var body io.Reader = io.LimitReader(resp.Body, limit+1)
	if onPercent != nil && resp.ContentLength > 0 {
		body = &counter{r: body, total: resp.ContentLength, on: onPercent, last: -1}
	}
	b, err := io.ReadAll(body)
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > limit {
		return nil, errors.New("файл слишком большой")
	}
	return b, nil
}

// unzip раскладывает архив в dst, убирая верхнюю папку (xray-client/).
func unzip(data []byte, dst string) error {
	zr, err := zip.NewReader(strings.NewReader(string(data)), int64(len(data)))
	if err != nil {
		return fmt.Errorf("архив повреждён: %w", err)
	}
	n := 0
	for _, f := range zr.File {
		name := filepath.ToSlash(f.Name)
		if i := strings.Index(name, "/"); i >= 0 {
			name = name[i+1:]
		}
		if name == "" || strings.HasSuffix(name, "/") {
			continue
		}
		// только плоские файлы, без выхода за папку
		if strings.Contains(name, "/") || strings.Contains(name, "..") {
			continue
		}
		if err := os.MkdirAll(dst, 0o755); err != nil {
			return err
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		w, err := os.Create(filepath.Join(dst, name))
		if err == nil {
			_, err = io.Copy(w, io.LimitReader(rc, 200<<20))
			if cerr := w.Close(); err == nil {
				err = cerr
			}
		}
		rc.Close()
		if err != nil {
			return err
		}
		n++
	}
	for _, need := range []string{"xray-svc.exe", "xray-client.exe"} {
		if _, err := os.Stat(filepath.Join(dst, need)); err != nil {
			return fmt.Errorf("в архиве нет %s", need)
		}
	}
	return nil
}

// Install переносит файлы из staged в target. Работающие exe и dll Windows
// не даёт перезаписать, но даёт переименовать: старые файлы становятся *.old
// и удаляются при следующем запуске (Cleanup). При ошибке всё возвращается.
func Install(staged, target string) error {
	entries, err := os.ReadDir(staged)
	if err != nil {
		return err
	}
	type moved struct {
		name   string
		hadOld bool
	}
	var done []moved
	rollback := func() {
		for i := len(done) - 1; i >= 0; i-- {
			p := filepath.Join(target, done[i].name)
			os.Remove(p)
			if done[i].hadOld {
				os.Rename(p+".old", p)
			}
		}
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		dst := filepath.Join(target, name)
		m := moved{name: name}
		if _, err := os.Stat(dst); err == nil {
			os.Remove(dst + ".old")
			if err := os.Rename(dst, dst+".old"); err != nil {
				rollback()
				return fmt.Errorf("%s: %w", name, err)
			}
			m.hadOld = true
		}
		done = append(done, m)
		if err := copyFile(filepath.Join(staged, name), dst); err != nil {
			rollback()
			return fmt.Errorf("%s: %w", name, err)
		}
	}
	return nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// Cleanup удаляет *.old и *.failed после обновления; занятые файлы останутся до следующего раза.
func Cleanup(target string) {
	for _, pat := range []string{"*.old", "*.failed"} {
		old, _ := filepath.Glob(filepath.Join(target, pat))
		for _, p := range old {
			os.Remove(p)
		}
	}
}

// counter сообщает процент прочитанного, только когда он меняется.
type counter struct {
	r     io.Reader
	n     int64
	total int64
	last  int
	on    func(int)
}

func (c *counter) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	if pct := int(c.n * 100 / c.total); pct != c.last && pct <= 100 {
		c.last = pct
		c.on(pct)
	}
	return n, err
}
