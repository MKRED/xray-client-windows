package control

import (
	"bufio"
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"testing"
	"time"
)

// Логин и пароль локального прокси включаются на ходу: старое соединение живёт, socks5 и
// http без пароля не пускаются, с паролем — пускаются. Выключение прокси закрывает порт.
func TestProxyAuthLive(t *testing.T) {
	echo := echoServer(t)
	portA := freePort(t)
	srv := ssServers(t, portA)
	defer srv.Close()

	dir := t.TempDir()
	s := Defaults()
	s.Tun, s.ProxyPort = false, freePort(t)
	if err := saveSettings(dir+"/settings.json", s); err != nil {
		t.Fatal(err)
	}
	c := New(dir, "test", false)
	defer c.Close()
	if _, err := c.AddLinks(fmt.Sprintf("ss://YWVzLTEyOC1nY206cGFzcw@127.0.0.1:%d#A", portA)); err != nil {
		t.Fatal(err)
	}
	if err := c.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	putty := socks(t, s.ProxyPort, echo)
	defer putty.Close()
	rd := bufio.NewReader(putty)
	echoLine(t, putty, rd, "before")

	save := func(n Settings) {
		t.Helper()
		if restarted, err := c.SaveSettings(context.Background(), n); err != nil || restarted {
			t.Fatalf("restarted=%v err=%v", restarted, err)
		}
	}
	n := c.Status().Settings
	n.ProxyAuth, n.ProxyUser, n.ProxyPass = true, "mikhail", "s3cret"
	save(n)
	echoLine(t, putty, rd, "after auth on")

	if socksNoAuthOK(t, n.ProxyPort) {
		t.Fatal("socks5 без пароля пустил")
	}
	if code := httpConnect(t, n.ProxyPort, echo, ""); code == http.StatusOK {
		t.Fatal("http без пароля пустил")
	}
	if code := httpConnect(t, n.ProxyPort, echo, "mikhail:wrong"); code == http.StatusOK {
		t.Fatal("http с чужим паролем пустил")
	}
	if code := httpConnect(t, n.ProxyPort, echo, "mikhail:s3cret"); code != http.StatusOK {
		t.Fatalf("http с паролем: %d", code)
	}

	// Включённый переключатель без пароля или без логина прокси не закрывает
	n.ProxyPass = ""
	save(n)
	if !socksNoAuthOK(t, n.ProxyPort) {
		t.Fatal("без пароля прокси должен пускать без него")
	}
	n.ProxyUser, n.ProxyPass = "", "s3cret"
	save(n)
	if !socksNoAuthOK(t, n.ProxyPort) {
		t.Fatal("без логина прокси должен пускать без пароля")
	}
	n.ProxyUser, n.ProxyPass = "ab", "s3cret"
	save(n)
	if !socksNoAuthOK(t, n.ProxyPort) {
		t.Fatal("логин короче 3 символов не должен включать пароль")
	}
	n.ProxyUser, n.ProxyPass = "абв", "123"
	save(n)
	if code := httpConnect(t, n.ProxyPort, echo, "абв:123"); code != http.StatusOK {
		t.Fatalf("3 символа: %d", code)
	}
	if socksNoAuthOK(t, n.ProxyPort) {
		t.Fatal("с логином и паролем по 3 символа пускает без них")
	}

	n.ProxyOff = true
	save(n)
	if conn, err := net.DialTimeout("tcp", "127.0.0.1:"+strconv.Itoa(n.ProxyPort), time.Second); err == nil {
		conn.Close()
		t.Fatal("выключенный прокси принимает соединения")
	}
	echoLine(t, putty, rd, "after proxy off")
}

// socksNoAuthOK — принимает ли прокси socks5 без пароля.
func socksNoAuthOK(t *testing.T, port int) bool {
	t.Helper()
	c, err := net.DialTimeout("tcp", "127.0.0.1:"+strconv.Itoa(port), 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(3 * time.Second))
	c.Write([]byte{5, 1, 0})
	resp := make([]byte, 2)
	if _, err := io.ReadFull(c, resp); err != nil {
		return false
	}
	return resp[1] == 0
}

// httpConnect — код ответа на CONNECT; auth — "логин:пароль" или пусто.
func httpConnect(t *testing.T, port int, target, auth string) int {
	t.Helper()
	c, err := net.DialTimeout("tcp", "127.0.0.1:"+strconv.Itoa(port), 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(5 * time.Second))
	req := "CONNECT " + target + " HTTP/1.1\r\nHost: " + target + "\r\n"
	if auth != "" {
		req += "Proxy-Authorization: Basic " + base64.StdEncoding.EncodeToString([]byte(auth)) + "\r\n"
	}
	c.Write([]byte(req + "\r\n"))
	resp, err := http.ReadResponse(bufio.NewReader(c), nil)
	if err != nil {
		return 0
	}
	resp.Body.Close()
	return resp.StatusCode
}
