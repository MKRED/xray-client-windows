// xray-proto — консольный прототип 0.0. Проверяет главное: смена сервера, обновление
// подписки и смена списка программ не пересоздают TUN. Смена сервера завершает прежние сеансы.
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mkred/xray-client-windows/internal/engine"
	"github.com/mkred/xray-client-windows/internal/links"
	"github.com/mkred/xray-client-windows/internal/logx"
	"github.com/mkred/xray-client-windows/internal/xconf"
)

var version = "0.0.0-dev"

// Settings — файл proto.json рядом с exe.
type Settings struct {
	Subscription string   `json:"subscription"`
	Links        []string `json:"links"`
	Tun          bool     `json:"tun"`
	ProxyPort    int      `json:"proxyPort"`
	Split        string   `json:"split"`
	Apps         []string `json:"apps"`
	BlockQuic    bool     `json:"blockQuic"`
	Verbose      bool     `json:"verbose"`
}

const sample = `{
  "subscription": "",
  "links": [],
  "tun": true,
  "proxyPort": 10808,
  "split": "only",
  "apps": ["putty.exe"],
  "blockQuic": true,
  "verbose": false
}
`

func main() {
	dir := exeDir()
	cfgPath := flag.String("config", filepath.Join(dir, "proto.json"), "файл настроек")
	flag.Bool("v", false, "подробный лог, включая каждое соединение ядра")
	flag.Parse()

	rot, err := logx.Setup(filepath.Join(dir, "logs", "app.log"), verboseFlag(), os.Stdout)
	if err != nil {
		fmt.Println("лог:", err)
		os.Exit(1)
	}
	defer rot.Close()
	if err := run(*cfgPath); err != nil {
		slog.Error(err.Error())
		fmt.Println("\nНажмите Enter, чтобы закрыть.")
		bufio.NewReader(os.Stdin).ReadString('\n')
		os.Exit(1)
	}
}

func run(cfgPath string) error {
	slog.Info("xray-proto запущен", "version", version)
	s, err := loadSettings(cfgPath)
	if err != nil {
		return err
	}
	if s.Tun && !isElevated() {
		return errors.New("для TUN нужны права администратора: запустите от имени администратора или поставьте \"tun\": false в proto.json")
	}

	profiles, err := collect(s)
	if err != nil {
		return err
	}
	if len(profiles) == 0 {
		return fmt.Errorf("нет серверов: заполните subscription или links в %s", cfgPath)
	}

	o := xconf.Options{Tun: s.Tun, ProxyPort: s.ProxyPort, Verbose: s.Verbose,
		Split: xconf.SplitMode(s.Split), Apps: s.Apps, BlockQuic: s.BlockQuic}
	start := time.Now()
	e, err := engine.Start(o, profiles)
	if err != nil {
		return err
	}
	defer func() {
		e.Close()
		slog.Info("ядро остановлено")
	}()
	logx.CaptureXray()
	slog.Info("ядро запущено", "servers", len(profiles), "tun", s.Tun, "proxy", s.ProxyPort,
		"split", s.Split, "apps", strings.Join(s.Apps, ","), "took", logx.Since(start))
	slog.Info("текущий сервер", "server", name(e, e.Current()))

	c := &console{e: e, s: s}
	c.help()
	return c.loop()
}

type console struct {
	e      *engine.Engine
	s      *Settings
	mu     sync.Mutex
	cancel context.CancelFunc
}

func (c *console) help() {
	fmt.Print(`
Команды:
  list                 серверы, * — текущий
  use N                переключить на сервер N с закрытием старых соединений
  ping                 проверить задержку всех серверов
  apps all|only|except [программа.exe ...]   раздельное туннелирование
  sub                  обновить подписку без перезапуска
  cycle N [сек]        переключиться N раз по кругу между серверами (по умолчанию каждые 5 с)
  stop                 остановить cycle
  status               текущее состояние
  quit                 выйти (TUN удаляется)

`)
}

func (c *console) loop() error {
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt)
	lines := make(chan string)
	go func() {
		sc := bufio.NewScanner(os.Stdin)
		for sc.Scan() {
			lines <- sc.Text()
		}
		close(lines)
	}()
	for {
		fmt.Print("> ")
		select {
		case <-sig:
			fmt.Println()
			return nil
		case line, ok := <-lines:
			if !ok {
				return nil
			}
			if quit := c.exec(strings.Fields(line)); quit {
				return nil
			}
		}
	}
}

func (c *console) exec(f []string) (quit bool) {
	if len(f) == 0 {
		return false
	}
	switch f[0] {
	case "quit", "exit", "q":
		return true
	case "help", "?":
		c.help()
	case "list", "ls":
		c.list()
	case "use":
		if len(f) < 2 {
			fmt.Println("use N")
			return
		}
		c.use(f[1], "вручную")
	case "ping":
		c.ping()
	case "apps":
		c.apps(f[1:])
	case "sub":
		c.sub()
	case "cycle":
		c.cycle(f[1:])
	case "stop":
		c.stopCycle()
	case "status":
		mode, apps := c.e.Split()
		fmt.Printf("работает %s · сервер %s · режим %s %s\n", c.e.Uptime().Round(time.Second), name(c.e, c.e.Current()), mode, strings.Join(apps, ","))
	default:
		fmt.Println("неизвестная команда, help — список")
	}
	return false
}

func (c *console) list() {
	cur := c.e.Current()
	for i, t := range c.e.Tags() {
		p, _ := c.e.Profile(t)
		mark := " "
		if t == cur {
			mark = "*"
		}
		up, down := c.e.Traffic(t)
		fmt.Printf("%s %2d  %-40s %-8s %s  ↑%s ↓%s\n", mark, i+1, p.Name, p.Protocol, p.Network, size(up), size(down))
	}
}

func (c *console) byNumber(s string) (string, bool) {
	n, err := strconv.Atoi(s)
	tags := c.e.Tags()
	if err != nil || n < 1 || n > len(tags) {
		fmt.Println("нет такого номера, list — список")
		return "", false
	}
	return tags[n-1], true
}

func (c *console) use(num, reason string) {
	tag, ok := c.byNumber(num)
	if !ok {
		return
	}
	from := c.e.Current()
	if err := c.e.Use(tag); err != nil {
		slog.Error("переключение", "err", err)
		return
	}
	slog.Info("переключение: сервер изменён, прежние соединения закрываются",
		"from", name(c.e, from), "to", name(c.e, tag), "reason", reason)
}

func (c *console) ping() {
	tags := c.e.Tags()
	type res struct {
		i   int
		d   time.Duration
		err error
	}
	out := make(chan res)
	for i, t := range tags {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
			defer cancel()
			d, err := c.e.Ping(ctx, t)
			out <- res{i, d, err}
		}()
	}
	r := make([]res, len(tags))
	for range tags {
		x := <-out
		r[x.i] = x
	}
	for i, x := range r {
		p, _ := c.e.Profile(tags[i])
		if x.err != nil {
			fmt.Printf("%2d  %-40s недоступен (%v)\n", i+1, p.Name, x.err)
			slog.Warn("пинг", "server", p.Name, "err", x.err)
		} else {
			fmt.Printf("%2d  %-40s %d мс\n", i+1, p.Name, x.d.Milliseconds())
		}
	}
}

func (c *console) apps(f []string) {
	if len(f) == 0 {
		fmt.Println("apps all | apps only putty.exe chrome.exe | apps except steam.exe")
		return
	}
	mode := xconf.SplitMode(f[0])
	if mode != xconf.SplitAll && mode != xconf.SplitOnly && mode != xconf.SplitExcept {
		fmt.Println("режим: all, only или except")
		return
	}
	if err := c.e.SetSplit(mode, f[1:]); err != nil {
		slog.Error("раздельное туннелирование", "err", err)
		return
	}
	slog.Info("раздельное туннелирование изменено без переподключения", "mode", mode, "apps", strings.Join(f[1:], ","))
}

func (c *console) sub() {
	if c.s.Subscription == "" {
		fmt.Println("в proto.json нет subscription")
		return
	}
	profiles, err := collect(c.s)
	if err != nil {
		slog.Error("подписка", "err", err)
		return
	}
	d, err := c.e.SyncServers(profiles)
	if err != nil {
		slog.Error("подписка", "err", err)
		return
	}
	slog.Info("подписка обновлена без перезапуска", "added", d.Added, "removed", d.Removed, "kept", d.Kept,
		"current", name(c.e, c.e.Current()))
}

func (c *console) cycle(f []string) {
	n, every := 10, 5*time.Second
	if len(f) > 0 {
		if v, err := strconv.Atoi(f[0]); err == nil {
			n = v
		}
	}
	if len(f) > 1 {
		if v, err := strconv.Atoi(f[1]); err == nil && v > 0 {
			every = time.Duration(v) * time.Second
		}
	}
	c.stopCycle()
	ctx, cancel := context.WithCancel(context.Background())
	c.mu.Lock()
	c.cancel = cancel
	c.mu.Unlock()
	slog.Info("cycle: начинаю переключения", "count", n, "every", every)
	go func() {
		for i := 0; i < n; i++ {
			select {
			case <-ctx.Done():
				return
			case <-time.After(every):
			}
			tags := c.e.Tags()
			cur := c.e.Current()
			next := 0
			for j, t := range tags {
				if t == cur {
					next = (j + 1) % len(tags)
				}
			}
			c.use(strconv.Itoa(next+1), fmt.Sprintf("cycle %d/%d", i+1, n))
		}
		slog.Info("cycle: готово, проверьте, что сессия PuTTY жива")
	}()
}

func (c *console) stopCycle() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cancel != nil {
		c.cancel()
		c.cancel = nil
	}
}

// collect — серверы из links и подписки.
func collect(s *Settings) ([]links.Profile, error) {
	var out []links.Profile
	for _, l := range s.Links {
		p, err := links.Parse(strings.TrimSpace(l))
		if err != nil {
			slog.Warn("ссылка не разобрана", "link", l, "err", err)
			continue
		}
		out = append(out, p)
	}
	if s.Subscription != "" {
		start := time.Now()
		resp, err := (&http.Client{Timeout: 20 * time.Second}).Get(s.Subscription)
		if err != nil {
			return nil, fmt.Errorf("подписка: %w", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("подписка: HTTP %d", resp.StatusCode)
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
		if err != nil {
			return nil, fmt.Errorf("подписка: %w", err)
		}
		got := links.ParseMany(string(body))
		slog.Info("подписка загружена", "url", s.Subscription, "servers", len(got), "took", logx.Since(start))
		out = append(out, got...)
	}
	return out, nil
}

func loadSettings(path string) (*Settings, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		if werr := os.WriteFile(path, []byte(sample), 0o644); werr != nil {
			return nil, werr
		}
		return nil, fmt.Errorf("создан %s — впишите подписку или ссылки и запустите снова", path)
	}
	if err != nil {
		return nil, err
	}
	s := &Settings{Split: "all"}
	if err := json.Unmarshal(raw, s); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return s, nil
}

func name(e *engine.Engine, tag string) string {
	if p, ok := e.Profile(tag); ok {
		return p.Name
	}
	return tag
}

func size(b int64) string {
	switch {
	case b >= 1<<30:
		return fmt.Sprintf("%.1fГБ", float64(b)/(1<<30))
	case b >= 1<<20:
		return fmt.Sprintf("%.1fМБ", float64(b)/(1<<20))
	case b >= 1<<10:
		return fmt.Sprintf("%.0fКБ", float64(b)/(1<<10))
	}
	return fmt.Sprintf("%dБ", b)
}

// verboseFlag — подробный лог до чтения настроек: ключ -v.
func verboseFlag() bool {
	for _, a := range os.Args[1:] {
		if a == "-v" || a == "--v" {
			return true
		}
	}
	return false
}

func exeDir() string {
	p, err := os.Executable()
	if err != nil {
		return "."
	}
	return filepath.Dir(p)
}
