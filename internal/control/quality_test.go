package control

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mkred/xray-client-windows/internal/api"
	"github.com/mkred/xray-client-windows/internal/engine"
)

func TestQualityScore(t *testing.T) {
	c := &Controller{s: Defaults(), stats: map[string][]pingBucket{}}
	c.s.Normalize()
	now := time.Now()
	// Нет замера скорости: неполная оценка — пинг и стабильность
	q := c.qualityLocked("a", 50, now)
	if q.Complete || q.Score != 50 || q.PingPts != 30 || q.StabPts != 20 || q.Uptime != -1 {
		t.Fatalf("без скорости: %+v", q)
	}
	// 25 Мбит/с из 50 — 25 баллов; пинг 275 мс — половина от 30; доступность 3 из 4 — 15
	c.recordSpeedLocked("a", 25, 5, now.Add(-time.Hour))
	h := now.Truncate(time.Hour).Unix()
	c.stats["a"] = []pingBucket{{Hour: h, OK: 3, Fail: 1}}
	q = c.qualityLocked("a", 275, now)
	if !q.Complete || q.SpeedPts != 25 || q.PingPts != 15 || q.StabPts != 15 || q.Score != 55 || q.Uptime != 75 || q.Mbps != 25 {
		t.Fatalf("полная: %+v", q)
	}
	// Замер старше суток — снова неполная, но скорость видна
	c.histLocked().Speeds["a"][0].At = now.Add(-25 * time.Hour).UnixMilli()
	if q = c.qualityLocked("a", 275, now); q.Complete || q.SpeedPts != 0 || q.Mbps != 25 {
		t.Fatalf("устаревший замер: %+v", q)
	}
	// Недоступен — ноль
	if q = c.qualityLocked("a", -1, now); q.Score != 0 {
		t.Fatalf("недоступен: %+v", q)
	}
	// Выбор по качеству: 10 баллов выигрыша, иначе остаёмся
	sc := func(tag string, ms int) int { return map[string]int{"a": 60, "b": 69, "c": 75}[tag] }
	d := map[string]int{"a": 50, "b": 300, "c": 400}
	if ch := betterInGroup("a", "b", d, sc); ch != nil {
		t.Fatalf("9 баллов — не повод: %+v", ch)
	}
	if ch := betterInGroup("a", "c", d, sc); ch == nil || ch.reason != "качество 75 против 60" {
		t.Fatalf("15 баллов: %+v", ch)
	}
	if ch := fastest("", []string{"a", "b", "c"}, d, true, sc); ch == nil || ch.tag != "c" || ch.reason != "лучшее качество" {
		t.Fatalf("подключение по качеству: %+v", ch)
	}
	if switchKind("качество 75 против 60", "") != api.SwitchFaster {
		t.Fatal("вид переключения по качеству")
	}
}

// speedServer — локальная замена speed.cloudflare.com: отдаёт ?bytes= нулей.
func speedServer(t *testing.T) {
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n, _ := strconv.Atoi(r.URL.Query().Get("bytes"))
		w.Header().Set("Content-Length", strconv.Itoa(n))
		buf := make([]byte, 32<<10)
		for n > 0 {
			k := min(n, len(buf))
			if _, err := w.Write(buf[:k]); err != nil {
				return
			}
			n -= k
		}
	}))
	old := engine.SpeedURL
	engine.SpeedURL = hs.URL + "/__down?bytes=%d"
	t.Cleanup(func() { hs.Close(); engine.SpeedURL = old })
}

// throttleProxy — TCP-прокладка к 127.0.0.1:port, ответ сервера идёт не быстрее *bps байт/с
// (0 — без ограничения).
func throttleProxy(t *testing.T, port int, bps *atomic.Int64) int {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			in, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				out, err := net.Dial("tcp", "127.0.0.1:"+strconv.Itoa(port))
				if err != nil {
					in.Close()
					return
				}
				go func() { io.Copy(out, in); out.Close() }()
				buf := make([]byte, 4<<10)
				for {
					n, err := out.Read(buf)
					if n > 0 {
						if _, werr := in.Write(buf[:n]); werr != nil {
							break
						}
						if r := bps.Load(); r > 0 {
							time.Sleep(time.Duration(int64(n) * int64(time.Second) / r))
						}
					}
					if err != nil {
						break
					}
				}
				in.Close()
			}()
		}
	}()
	return l.Addr().(*net.TCPAddr).Port
}

// Тест скорости через работающее ядро, затем автопроверка: текущий сервер стал медленным —
// служба уходит на быстрый, не трогая открытое соединение, а переключение видно в «Статистике».
func TestSpeedTestAndAutoCheck(t *testing.T) {
	speedServer(t)
	oldProbe, oldTick := probeEvery, autoTick
	probeEvery, autoTick = 300*time.Millisecond, 100*time.Millisecond
	t.Cleanup(func() { probeEvery, autoTick = oldProbe, oldTick })

	echo := echoServer(t)
	portA, portB := freePort(t), freePort(t)
	srv := ssServers(t, portA, portB)
	defer srv.Close()
	bpsA, bpsB := new(atomic.Int64), new(atomic.Int64)
	proxyA, proxyB := throttleProxy(t, portA, bpsA), throttleProxy(t, portB, bpsB)

	dir := t.TempDir()
	s := Defaults()
	s.Tun, s.ProxyPort = false, freePort(t)
	s.Mode = api.ModeManual
	s.SpeedTestMb = 1
	if err := saveSettings(dir+"/settings.json", s); err != nil {
		t.Fatal(err)
	}
	c := New(dir, "test", false)
	defer c.Close()
	if _, err := c.AddLinks(fmt.Sprintf("ss://YWVzLTEyOC1nY206cGFzcw@127.0.0.1:%d#A\nss://YWVzLTEyOC1nY206cGFzcw@127.0.0.1:%d#B", proxyA, proxyB)); err != nil {
		t.Fatal(err)
	}
	ids := map[string]string{}
	for _, sv := range c.Status().Servers {
		ids[sv.Name] = sv.ID
	}
	if err := c.SpeedTest(nil, "x", true); err == nil {
		t.Fatal("без подключения тест скорости не идёт")
	}
	if err := c.Use(ids["A"]); err != nil {
		t.Fatal(err)
	}
	if err := c.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "подключение на A", func() bool { return c.Status().Current == ids["A"] })

	putty := socks(t, s.ProxyPort, echo)
	defer putty.Close()
	rd := bufio.NewReader(putty)
	echoLine(t, putty, rd, "before")

	// 1. Ручной тест всех серверов через ipc
	if _, err := c.Handle(context.Background(), "speedTest", []byte(`{"title":"Все","all":true}`)); err != nil {
		t.Fatal(err)
	}
	if st := c.Status(); st.Speed == nil || len(st.Speed.IDs) != 2 {
		t.Fatalf("прогон не виден в статусе: %+v", st.Speed)
	}
	waitFor(t, "конец прогона", func() bool { return c.Status().Speed == nil })
	for _, sv := range c.Status().Servers {
		if sv.Q.Mbps <= 0 || sv.Q.SizeMb != 1 || sv.Q.At == 0 {
			t.Fatalf("%s: замер не записан: %+v", sv.Name, sv.Q)
		}
	}
	if h := c.QualityHist(); len(h.Speeds[ids["A"]]) != 1 || len(h.Pings[ids["B"]]) == 0 {
		t.Fatalf("история: %+v", h)
	}
	if c.Status().Settings.SweepLastAt.IsZero() {
		t.Fatal("«Проверить все» сдвигает плановую проверку")
	}
	// Тест — не трафик человека: 2 МБ не попали в статистику
	time.Sleep(1200 * time.Millisecond)
	if st := c.Stats(); st.Session[0] > 200_000 {
		t.Fatalf("тест скорости попал в трафик: %d", st.Session[0])
	}
	echoLine(t, putty, rd, "after speed test")

	// 2. Остановка прогона
	bpsA.Store(100_000)
	if err := c.SpeedTest([]string{ids["A"]}, "A", false); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "A качается", func() bool { st := c.Status(); return st.Speed != nil && st.Speed.Bytes > 0 })
	c.StopSpeed()
	if c.Status().Speed != nil {
		t.Fatal("остановка сразу видна")
	}
	time.Sleep(300 * time.Millisecond)
	if n := len(c.QualityHist().Speeds[ids["A"]]); n != 1 {
		t.Fatalf("остановленный замер не пишется: %d", n)
	}

	// 3. Автопроверка: A медленный (~0,8 Мбит/с), B быстрый. Режим «Быстрый» по качеству.
	c.mu.Lock()
	c.s.Metric, c.s.AutoCheck, c.s.SlowMbps = api.MetricQuality, true, 5
	c.histLocked().Speeds = nil // замеры «старые» — кандидатов меряем заново
	c.mu.Unlock()
	if err := c.SetMode(api.ModeFastest); err != nil {
		t.Fatal(err)
	}
	time.Sleep(500 * time.Millisecond)
	if c.Status().Current != ids["A"] {
		// выбор по качеству без замеров мог уйти на B — вернём A, режим останется авто
		c.mu.Lock()
		c.e.Use(c.tagByIDLocked(ids["A"]))
		c.mu.Unlock()
	}
	waitFor2(t, 30*time.Second, "уход с медленного A", func() bool { return c.Status().Current == ids["B"] })
	st := c.Status()
	if st.Switch == nil || !strings.HasPrefix(st.Switch.Reason, "медленно") {
		t.Fatalf("причина: %+v", st.Switch)
	}
	if sw := c.Stats().Switch[0]; sw.Kind != api.SwitchSlow || sw.From != "A" || sw.To != "B" {
		t.Fatalf("в статистике: %+v", sw)
	}
	if st.Auto == nil {
		t.Fatal("статус автопроверки")
	}
	echoLine(t, putty, rd, "after auto switch") // открытое через A живо
}

func waitFor2(t *testing.T, d time.Duration, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("не дождались: %s", what)
}
