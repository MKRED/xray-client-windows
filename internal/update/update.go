// Package update — обновление программы из релизов GitHub: поиск новой версии,
// скачивание установщика .msi и проверка sha256 по checksums.txt. Ставит его
// установщик Windows (msiexec), этого пакет не делает.
package update

import (
	"bufio"
	"bytes"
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
	Version  string // без «v»
	Notes    string
	Page     string
	FileURL  string
	FileName string
	SumsURL  string
}

// MSIFile — имя скачанного установщика в папке версии.
const MSIFile = "CrossWay.msi"

// AssetName — установщик в релизе для версии.
func AssetName(version string) string {
	return "CrossWay-" + version + "-windows-amd64.msi"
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
	DisableKeepAlives:   true, // Каждый запрос учитывает текущий маршрут и состояние VPN.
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
	req.Header.Set("User-Agent", "crossway-windows")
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
		rel := &Release{Version: v, Notes: r.Body, Page: r.Page, FileName: AssetName(v)}
		for _, a := range r.Assets {
			switch a.Name {
			case rel.FileName:
				rel.FileURL = a.URL
			case "checksums.txt":
				rel.SumsURL = a.URL
			}
		}
		if rel.FileURL != "" && rel.SumsURL != "" {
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

// Progress получает этапы и долю скачанного файла (0–100).
type Progress func(stage string, percent int)

// msiMagic — начало файла .msi (составной документ OLE).
var msiMagic = []byte{0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1}

// Download скачивает установщик, сверяет sha256 с checksums.txt и кладёт его в
// dir/<версия>/CrossWay.msi. Возвращает путь к нему.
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
		if len(f) == 2 && strings.TrimPrefix(f[1], "*") == r.FileName {
			want = strings.ToLower(f[0])
		}
	}
	if want == "" {
		return "", fmt.Errorf("в checksums.txt нет %s", r.FileName)
	}
	data, err := fetch(ctx, r.FileURL, 200<<20, func(p int) { progress("download", p) })
	if err != nil {
		return "", fmt.Errorf("%s: %w", r.FileName, err)
	}
	progress("verify", 100)
	got := sha256.Sum256(data)
	if hex.EncodeToString(got[:]) != want {
		return "", errors.New("контрольная сумма не совпала, обновление отменено")
	}
	if !bytes.HasPrefix(data, msiMagic) {
		return "", errors.New("скачанный файл не установщик Windows")
	}
	out := filepath.Join(dir, r.Version)
	os.RemoveAll(out)
	if err := os.MkdirAll(out, 0o755); err != nil {
		return "", err
	}
	path := filepath.Join(out, MSIFile)
	if err := os.WriteFile(path, data, 0o644); err != nil {
		os.RemoveAll(out)
		return "", err
	}
	return path, nil
}

func fetch(ctx context.Context, url string, limit int64, onPercent func(int)) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "crossway-windows")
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
