package control

import (
	"archive/zip"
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
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mkred/xray-client-windows/internal/api"
	"github.com/mkred/xray-client-windows/internal/ipc"
	"github.com/mkred/xray-client-windows/internal/update"
	"github.com/mkred/xray-client-windows/internal/xconf"
)

// freePort — порт, свободный и для TCP, и для UDP (shadowsocks слушает оба).
// Windows держит диапазоны портов под Hyper-V и т. п.: TCP там может быть
// свободен, а UDP занят, поэтому проверяем оба и при отказе берём другой.
func freePort(t *testing.T) int {
	for i := 0; i < 50; i++ {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		port := l.Addr().(*net.TCPAddr).Port
		u, err := net.ListenPacket("udp", "127.0.0.1:"+strconv.Itoa(port))
		l.Close()
		if err == nil {
			u.Close()
			return port
		}
	}
	t.Fatal("нет свободного порта для TCP и UDP")
	return 0
}

// Полный цикл через ipc, как это делает окно.
func TestControllerOverIPC(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "logs"), 0o755)
	os.WriteFile(filepath.Join(dir, "logs", "app.log"), []byte("a\nb\nc\n"), 0o644)
	s := Defaults()
	s.Tun = false
	s.ProxyPort = freePort(t)
	// старый формат (до 0.2.3): ссылки переносятся в «Мои серверы»
	s.LegacyLinks = []string{
		"ss://YWVzLTEyOC1nY206cGFzcw@127.0.0.1:1#A",
		"ss://YWVzLTEyOC1nY206cGFzcw@127.0.0.1:2#B",
	}
	if err := saveSettings(filepath.Join(dir, "settings.json"), s); err != nil {
		t.Fatal(err)
	}

	c := New(dir, "test", false)
	defer c.Close()
	// На Windows — настоящий именованный канал, в остальных системах — unix-сокет
	addr := filepath.Join(dir, "x.sock")
	if runtime.GOOS == "windows" {
		addr = fmt.Sprintf(`\\.\pipe\xray-client-test-%d`, time.Now().UnixNano())
	}
	l, err := ipc.Listen(addr)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go ipc.Serve(l, c.Handle)

	cl := ipc.NewClient(addr)
	defer cl.Close()
	ctx := context.Background()
	var st Status
	call := func(method string, params, out any) {
		t.Helper()
		if err := cl.Call(ctx, method, params, out); err != nil {
			t.Fatalf("%s: %v", method, err)
		}
	}

	call("status", nil, &st)
	if st.State != "off" || len(st.Settings.Manual) != 2 || len(st.Servers) != 2 {
		t.Fatalf("before connect: %+v", st)
	}
	a, b := st.Servers[0].ID, st.Servers[1].ID
	call("connect", nil, nil)
	call("status", nil, &st)
	if st.State != "on" || len(st.Servers) != 2 || st.Current != a {
		t.Fatalf("after connect: %+v", st)
	}

	call("use", map[string]string{"id": b}, nil)
	call("split", map[string]any{"mode": "only", "apps": []string{"PuTTY.exe", " putty.exe "}}, nil)
	call("status", nil, &st)
	if st.Current != b || st.Settings.Split != xconf.SplitOnly || len(st.Settings.Apps) != 1 || st.Settings.Apps[0] != "putty.exe" {
		t.Fatalf("after use/split: current=%s split=%s apps=%v", st.Current, st.Settings.Split, st.Settings.Apps)
	}

	// Смена порта — на ходу, без перезапуска ядра; выбранный сервер сохраняется
	n := st.Settings
	n.ProxyPort = freePort(t)
	var r map[string]bool
	call("saveSettings", n, &r)
	call("status", nil, &st)
	if r["restarted"] || st.State != "on" || st.Current != b || st.Settings.ProxyPort != n.ProxyPort {
		t.Fatalf("after port change: %v %+v", r, st)
	}

	// Смена только списка программ — без перезапуска
	n.Apps = []string{"chrome.exe"}
	call("saveSettings", n, &r)
	if r["restarted"] {
		t.Fatal("split change restarted the core")
	}

	var lines []string
	call("logs", map[string]int{"n": 2}, &lines)
	if len(lines) != 2 || lines[1] != "c" {
		t.Fatalf("logs %v", lines)
	}

	call("disconnect", nil, nil)
	call("status", nil, &st)
	if st.State != "off" || len(st.Servers) != 2 || st.Current != b {
		t.Fatalf("after disconnect: %+v", st)
	}

	// Настройки пережили перезапуск службы
	c2 := New(dir, "test", false)
	if c2.s.Selected == "" || c2.s.Split != xconf.SplitOnly || c2.s.Apps[0] != "chrome.exe" {
		t.Fatalf("persisted: %+v", c2.s)
	}

	if err := cl.Call(ctx, "nope", nil, nil); err == nil {
		t.Fatal("unknown method accepted")
	}
	// TUN без прав администратора — понятная ошибка
	n.Tun = true
	c3 := New(t.TempDir(), "test", false)
	c3.s = n
	if err := c3.Connect(ctx); err == nil {
		t.Fatal("tun without admin accepted")
	}
}

// Пустые списки уходят в окно как [], а не null: на null страница настроек падала.
func TestEmptyListsAreArrays(t *testing.T) {
	c := New(t.TempDir(), "test", false)
	raw, err := json.Marshal(c.Status())
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{`"apps":null`, `"subscriptions":null`, `"manual":null`, `"excluded":null`, `"servers":null`} {
		if strings.Contains(string(raw), bad) {
			t.Fatalf("status has %s: %s", bad, raw)
		}
	}
}

// Проверка и установка обновления: скачивается .msi, по «Обновить» запускается
// установщик. Если служба после него запустилась прежней версией — это видно.
func TestUpdateFlow(t *testing.T) {
	msi := []byte{0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1, 'n', 'e', 'w'}
	sum := sha256.Sum256(msi)
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/releases":
			fmt.Fprintf(w, `[{"tag_name":"v0.2.0","assets":[{"name":"CrossWay-0.2.0-windows-amd64.msi","browser_download_url":"%[1]s/msi"},{"name":"checksums.txt","browser_download_url":"%[1]s/sums"}]}]`, srv.URL)
		case "/msi":
			w.Write(msi)
		case "/sums":
			fmt.Fprintf(w, "%s  CrossWay-0.2.0-windows-amd64.msi\n", hex.EncodeToString(sum[:]))
		}
	}))
	defer srv.Close()

	data := t.TempDir()
	c := New(data, "0.1.1", false)
	c.UpdateAPI = srv.URL + "/releases"
	ran := make(chan string, 1)
	var pendingSeen atomic.Bool
	c.Installer = func(path string) error {
		if p := update.ReadPending(data); p != nil && p.From == "0.1.1" && p.To == "0.2.0" {
			pendingSeen.Store(true)
		}
		ran <- path
		return errors.New("код 1603")
	}

	if _, err := c.Handle(context.Background(), "applyUpdate", nil); err == nil {
		t.Fatal("apply without check accepted")
	}
	c.CheckUpdate(context.Background())
	if u := c.Status().Update; (u.State != "downloading" && u.State != "ready") || u.Version != "0.2.0" {
		t.Fatalf("check: %+v", u)
	}
	// скачивается само, но без «Обновить» ничего не ставится
	for i := 0; i < 200 && c.Status().Update.State != "ready"; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	if u := c.Status().Update; u.State != "ready" || u.Progress != 100 {
		t.Fatalf("download: %+v", u)
	}
	select {
	case <-ran:
		t.Fatal("installed before confirmation")
	default:
	}
	// повторная проверка не скачивает заново и помнит «Отменить»
	c.DismissUpdate()
	c.CheckUpdate(context.Background())
	if u := c.Status().Update; u.State != "ready" || !u.Dismissed {
		t.Fatalf("recheck: %+v", u)
	}
	if _, err := c.Handle(context.Background(), "applyUpdate", nil); err != nil {
		t.Fatal(err)
	}
	var path string
	select {
	case path = <-ran:
	case <-time.After(5 * time.Second):
		t.Fatal("installer not started")
	}
	if b, _ := os.ReadFile(path); !bytes.Equal(b, msi) || !pendingSeen.Load() {
		t.Fatalf("installer got %s, pending=%v", path, pendingSeen.Load())
	}
	// установщик не сработал: служба жива, кнопка снова доступна, ошибка видна
	for i := 0; i < 200 && c.Status().Update.State != "ready"; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	if u := c.Status().Update; u.State != "ready" || !strings.Contains(u.Error, "1603") || update.ReadPending(data) != nil {
		t.Fatalf("after failed installer: %+v", u)
	}

	// Установщик откатился уже после остановки службы: запустилась прежняя версия.
	// Она пишет failed (в программе это делает announce) и эту версию не предлагает.
	update.WriteFailed(data, update.Failed{From: "0.1.1", To: "0.2.0", Reason: "установщик не поставил новую версию"})
	c2 := New(data, "0.1.1", false)
	c2.Installer, c2.UpdateAPI = func(string) error { return nil }, srv.URL+"/releases"
	if u := c2.Status().Update; !strings.Contains(u.Failed, "v0.2.0 не установилась, осталась v0.1.1: ") {
		t.Fatalf("%+v", u)
	}
	c2.CheckUpdate(context.Background())
	if u := c2.Status().Update; u.State != "idle" || u.Failed == "" {
		t.Fatalf("bad version offered again: %+v", u)
	}
}

// Источники как в Android: несколько подписок, выключение, исключения по словам,
// свои серверы. Всё меняется на работающем ядре без перезапуска.
func TestSources(t *testing.T) {
	subs := map[string]string{
		"/a": "ss://YWVzLTEyOC1nY206cGFzcw@127.0.0.1:11#Нидерланды\nss://YWVzLTEyOC1nY206cGFzcw@127.0.0.1:12#Россия осталось 3 дня\n",
		"/b": "ss://YWVzLTEyOC1nY206cGFzcw@127.0.0.1:21#Финляндия\n",
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("User-Agent") != "v2rayNG/2.0" {
			t.Errorf("user agent %q", r.Header.Get("User-Agent"))
		}
		body, ok := subs[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("subscription-userinfo", "upload=1; download=2; total=100; expire=1900000000")
		fmt.Fprint(w, body)
	}))
	defer srv.Close()

	dir := t.TempDir()
	c := New(dir, "test", false)
	defer c.Close()
	c.s.Tun, c.s.ProxyPort = false, freePort(t)
	ctx := context.Background()

	idA, err := c.AddSubscription(ctx, srv.URL+"/a", "")
	if err != nil {
		t.Fatal(err)
	}
	idB, _ := c.AddSubscription(ctx, srv.URL+"/b", "Своя")
	if _, err := c.AddSubscription(ctx, srv.URL+"/missing", "Битая"); err == nil {
		t.Fatal("broken subscription gave no error")
	}
	st := c.Status()
	if len(st.Settings.Subscriptions) != 3 || st.Settings.Subscriptions[0].Name != "127.0.0.1" ||
		st.Settings.Subscriptions[0].Info == nil || st.Settings.Subscriptions[0].Info.Total != 100 ||
		st.Settings.Subscriptions[2].Error == "" || len(st.Servers) != 3 {
		t.Fatalf("after add: %+v", st)
	}
	if err := c.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	inEngine := func() int { c.mu.Lock(); defer c.mu.Unlock(); return len(c.e.Tags()) }
	if inEngine() != 3 {
		t.Fatalf("engine has %d", inEngine())
	}
	on := func() (ids []string) {
		for _, s := range c.Status().Servers {
			if s.Off == "" {
				ids = append(ids, s.ID)
			}
		}
		return
	}

	words := []string{"осталось"}
	if err := c.UpdateSubscription(SubPatch{ID: idA, Exclude: &words}); err != nil {
		t.Fatal(err)
	}
	if st := c.Status(); st.Servers[1].Off != "word:осталось" || inEngine() != 2 {
		t.Fatalf("word exclude: %+v engine=%d", st.Servers[1], inEngine())
	}
	f := false
	if err := c.UpdateSubscription(SubPatch{ID: idB, Enabled: &f}); err != nil {
		t.Fatal(err)
	}
	if len(on()) != 1 || inEngine() != 1 {
		t.Fatalf("sub disabled: on=%v engine=%d", on(), inEngine())
	}
	n, err := c.AddLinks("ss://YWVzLTEyOC1nY206cGFzcw@127.0.0.1:31#Мой VPS\nмусор")
	if err != nil || n != 1 {
		t.Fatalf("addLinks %d %v", n, err)
	}
	mine := c.Status().Servers[len(c.Status().Servers)-1]
	name := "VPS дома"
	if err := c.UpdateServer(ServerPatch{ID: mine.ID, Name: &name}); err != nil {
		t.Fatal(err)
	}
	if err := c.UpdateServer(ServerPatch{ID: c.Status().Servers[0].ID, Name: &name}); err == nil {
		t.Fatal("renamed a subscription server")
	}
	if err := c.UpdateServer(ServerPatch{ID: c.Status().Servers[0].ID, Enabled: &f}); err != nil {
		t.Fatal(err)
	}
	if ids := on(); len(ids) != 1 || ids[0] != mine.ID || inEngine() != 1 {
		t.Fatalf("manual exclude: on=%v engine=%d", ids, inEngine())
	}
	if l, _ := c.ServerLink(mine.ID); !strings.HasPrefix(l, "ss://") {
		t.Fatalf("link %q", l)
	}

	// всё пережило перезапуск службы, серверы подписок — из кэша без сети
	c.Disconnect()
	srv.Close()
	c2 := New(dir, "test", false)
	st = c2.Status()
	if len(st.Servers) != 4 || st.Servers[3].Name != "VPS дома" || len(st.Settings.Excluded) != 1 {
		t.Fatalf("persisted: %+v", st)
	}
	if err := c2.RemoveServer(mine.ID); err != nil {
		t.Fatal(err)
	}
	if err := c2.RemoveSubscription(idA); err != nil {
		t.Fatal(err)
	}
	if st := c2.Status(); len(st.Servers) != 1 || len(st.Settings.Subscriptions) != 2 {
		t.Fatalf("after remove: %+v", st)
	}
}

func TestExportLogs(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "logs"), 0o755)
	os.WriteFile(filepath.Join(dir, "logs", "app.log"), []byte("now\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "logs", "app.1.log"), []byte("before\n"), 0o644)
	c := New(dir, "0.4.0", false)
	c.AddLinks("vless://11111111-2222-3333-4444-555555555555@nl.example.com:443?security=reality#NL")
	c.s.Subscriptions = append(c.s.Subscriptions, api.Subscription{ID: "a", Name: "P", URL: "https://sub.example.com/api/sub/SECRETTOKEN"})
	z, err := c.ExportLogs()
	if err != nil {
		t.Fatal(err)
	}
	zr, err := zip.NewReader(bytes.NewReader(z.Data), int64(len(z.Data)))
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]string{}
	for _, f := range zr.File {
		r, _ := f.Open()
		b, _ := io.ReadAll(r)
		names[f.Name] = string(b)
	}
	if names["logs/app.log"] != "now\n" || names["logs/app.1.log"] != "before\n" || !strings.Contains(names["info.txt"], "0.4.0") {
		t.Fatal(names)
	}
	set := names["settings.json"]
	if strings.Contains(set, "SECRETTOKEN") || strings.Contains(set, "11111111-2222") || !strings.Contains(set, "sub.example.com") {
		t.Fatal(set)
	}
	if c.s.Subscriptions[0].URL != "https://sub.example.com/api/sub/SECRETTOKEN" {
		t.Fatal("экспорт испортил настройки")
	}
	if !strings.HasSuffix(z.Name, ".zip") {
		t.Fatal(z.Name)
	}
}

// «Отменить» во время скачивания: скачивание встаёт, само не возобновляется,
// а «Проверить» начинает заново.
func TestCancelUpdate(t *testing.T) {
	release := make(chan struct{})
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/releases":
			fmt.Fprintf(w, `[{"tag_name":"v0.2.0","assets":[{"name":"CrossWay-0.2.0-windows-amd64.msi","browser_download_url":"%[1]s/msi"},{"name":"checksums.txt","browser_download_url":"%[1]s/sums"}]}]`, srv.URL)
		case "/sums":
			fmt.Fprintf(w, "%064x  CrossWay-0.2.0-windows-amd64.msi\n", 0)
		case "/msi":
			w.Header().Set("Content-Length", "100000")
			w.Write(make([]byte, 1000))
			w.(http.Flusher).Flush()
			select { // висит, пока клиент не оборвёт
			case <-r.Context().Done():
			case <-release:
			}
		}
	}))
	defer srv.Close()
	defer close(release)

	c := New(t.TempDir(), "0.1.1", false)
	c.Installer, c.UpdateAPI = func(string) error { return nil }, srv.URL+"/releases"
	// Дожидаемся начала и конца обеих загрузок: следующий тест меняет update.Dial.
	cancelDownload := func() {
		t.Helper()
		waitFor(t, "начало загрузки", func() bool { return c.Status().Update.Progress > 0 })
		c.CancelUpdate()
		if u := c.Status().Update; u.State != "cancelled" || u.Version != "0.2.0" {
			t.Fatalf("cancel: %+v", u)
		}
		waitFor(t, "завершение отменённой загрузки", func() bool {
			c.mu.Lock()
			defer c.mu.Unlock()
			return c.dlCancel == nil
		})
	}
	c.CheckUpdate(context.Background())
	cancelDownload()
	// горутина скачивания завершилась и состояние не перетёрла
	if u := c.Status().Update; u.State != "cancelled" || u.Error != "" || c.staged != "" {
		t.Fatalf("after cancel: %+v", u)
	}
	c.CheckUpdate(context.Background())
	if u := c.Status().Update; u.State != "downloading" {
		t.Fatalf("recheck: %+v", u)
	}
	cancelDownload()
}

// Без VPN обновление качается напрямую через update.Dial контроллера.
func TestUpdateDialDirectWhenOff(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		if cn, err := ln.Accept(); err == nil {
			cn.Close()
		}
	}()
	c := New(t.TempDir(), "0.1.1", false)
	c.s.UpdateViaVPN = true // VPN выключен — всё равно напрямую
	cn, err := update.Dial(context.Background(), "tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	cn.Close()
	if r := c.updateRouteLocked(); !strings.Contains(r, "напрямую") {
		t.Fatalf("route %q", r)
	}
}

// Новая ссылка у подписки: id тот же, серверы сразу скачиваются по ней. Битая ссылка
// всё равно сохраняется, а старые серверы остаются до удачного обновления.
func TestSubscriptionURLChange(t *testing.T) {
	subs := map[string]string{
		"/old": "ss://YWVzLTEyOC1nY206cGFzcw@127.0.0.1:11#Старый\n",
		"/new": "ss://YWVzLTEyOC1nY206cGFzcw@127.0.0.1:21#Новый 1\nss://YWVzLTEyOC1nY206cGFzcw@127.0.0.1:22#Новый 2\n",
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, ok := subs[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, body)
	}))
	defer srv.Close()
	c := New(t.TempDir(), "test", false)
	defer c.Close()
	c.s.Tun, c.s.ProxyPort = false, freePort(t)
	ctx := context.Background()
	id, err := c.AddSubscription(ctx, srv.URL+"/old", "Моя")
	if err != nil {
		t.Fatal(err)
	}
	words := []string{"слово"}
	c.UpdateSubscription(SubPatch{ID: id, Exclude: &words})
	upd := func(url, name string) map[string]string {
		raw, _ := json.Marshal(map[string]string{"id": id, "url": url, "name": name})
		r, err := c.Handle(ctx, "updateSubscription", raw)
		if err != nil {
			t.Fatal(err)
		}
		m, _ := r.(map[string]string)
		return m
	}
	servers := func() (n []string) {
		for _, s := range c.Status().Servers {
			if s.Source == id {
				n = append(n, s.Name)
			}
		}
		return
	}

	if r := upd("  "+srv.URL+"/n\new ", "Другая"); r["error"] != "" {
		t.Fatalf("new url: %v", r)
	}
	b := c.Status().Settings.Subscriptions[0]
	if b.ID != id || b.URL != srv.URL+"/new" || b.Name != "Другая" || len(b.Exclude) != 1 || len(servers()) != 2 {
		t.Fatalf("after change: %+v %v", b, servers())
	}

	if r := upd(srv.URL+"/broken", "Другая"); r["error"] == "" {
		t.Fatal("broken url gave no error")
	}
	b = c.Status().Settings.Subscriptions[0]
	if b.URL != srv.URL+"/broken" || b.Error == "" || len(servers()) != 2 {
		t.Fatalf("broken url: %+v %v", b, servers())
	}

	raw, _ := json.Marshal(map[string]string{"id": id, "url": "ftp://x"})
	if _, err := c.Handle(ctx, "updateSubscription", raw); err == nil {
		t.Fatal("ftp url accepted")
	}
}

func TestApplyRefreshesReadyUpdate(t *testing.T) {
	msi := []byte{0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1, 14}
	sum := sha256.Sum256(msi)
	var online atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !online.Load() {
			w.WriteHeader(503)
			return
		}
		switch r.URL.Path {
		case "/releases":
			fmt.Fprintf(w, `[{"tag_name":"v0.7.14","assets":[{"name":"CrossWay-0.7.14-windows-amd64.msi","browser_download_url":"http://%[1]s/msi"},{"name":"checksums.txt","browser_download_url":"http://%[1]s/sums"}]}]`, r.Host)
		case "/msi":
			w.Write(msi)
		case "/sums":
			fmt.Fprintf(w, "%x  CrossWay-0.7.14-windows-amd64.msi\n", sum)
		}
	}))
	defer srv.Close()
	c := New(t.TempDir(), "0.7.12", false)
	c.UpdateAPI = srv.URL + "/releases"
	c.Installer = func(string) error { t.Error("unexpected installation"); return errors.New("unexpected installation") }
	c.staged = "old.msi"
	c.rel = &update.Release{Version: "0.7.13"}
	c.upd.State, c.upd.Version, c.upd.Dismissed = "ready", "0.7.13", true
	ctx := context.Background()
	if _, err := c.Handle(ctx, "applyUpdate", nil); err == nil || c.Status().Update.State != "ready" || c.staged != "old.msi" {
		t.Fatal("failed check must preserve staged update")
	}
	online.Store(true)
	if _, err := c.Handle(ctx, "applyUpdate", nil); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 200 && c.Status().Update.State == "downloading"; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	if u := c.Status().Update; u.State != "ready" || u.Version != "0.7.14" || u.Dismissed {
		t.Fatalf("new release: %+v", u)
	}
	if data, err := os.ReadFile(c.staged); err != nil || !bytes.Equal(data, msi) {
		t.Fatal("wrong MSI", err)
	}
}
