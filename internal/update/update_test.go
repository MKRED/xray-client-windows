package update

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func server(t *testing.T, exeData []byte, sum string) *httptest.Server {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/releases":
			fmt.Fprintf(w, `[
			 {"tag_name":"v0.3.0","draft":true,"assets":[]},
			 {"tag_name":"v0.2.0","body":"новое","html_url":"https://example/v0.2.0","assets":[
			   {"name":"xray-client-0.2.0-windows-amd64.zip","browser_download_url":"%[1]s/old"},
			   {"name":"CrossWay-0.2.0-windows-amd64.exe","browser_download_url":"%[1]s/exe"},
			   {"name":"checksums.txt","browser_download_url":"%[1]s/sums"}]},
			 {"tag_name":"v0.1.5","assets":[
			   {"name":"CrossWay-0.1.5-windows-amd64.exe","browser_download_url":"%[1]s/exe"},
			   {"name":"checksums.txt","browser_download_url":"%[1]s/sums"}]},
			 {"tag_name":"v0.10.0","assets":[]}
			]`, srv.URL)
		case "/exe":
			w.Write(exeData)
		case "/sums":
			fmt.Fprintf(w, "abc  xray-client-0.2.0-windows-amd64.zip\n%s  CrossWay-0.2.0-windows-amd64.exe\n", sum)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestNewer(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{{"0.2.0", "0.1.1", true}, {"0.10.0", "0.9.9", true}, {"0.1.1", "0.1.1", false}, {"0.1.0", "0.1.1", false}, {"0.2.0", "0.0.0-abc", false}} {
		if got := Newer(c.a, c.b); got != c.want {
			t.Errorf("Newer(%s,%s)=%v", c.a, c.b, got)
		}
	}
}

func TestDownloadAndInstall(t *testing.T) {
	data := []byte("MZ-new")
	h := sha256.Sum256(data)
	srv := server(t, data, hex.EncodeToString(h[:]))
	ctx := context.Background()

	if r, err := Latest(ctx, srv.URL+"/releases", "0.0.0-dev"); err != nil || r != nil {
		t.Fatalf("dev build must not update: %v %v", r, err)
	}
	r, err := Latest(ctx, srv.URL+"/releases", "0.1.1")
	if err != nil || r == nil || r.Version != "0.2.0" || r.Notes != "новое" {
		t.Fatalf("latest: %+v %v", r, err)
	}
	if r, _ := Latest(ctx, srv.URL+"/releases", "0.2.0"); r != nil {
		t.Fatalf("no update expected, got %+v", r)
	}

	staged, err := Download(ctx, r, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	target := t.TempDir()
	os.WriteFile(filepath.Join(target, "CrossWay.exe"), []byte("MZ-old"), 0o644)
	os.WriteFile(filepath.Join(target, "wintun.dll"), []byte("dll"), 0o644)
	if err := Install(staged, target); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"CrossWay.exe": "MZ-new", "CrossWay.exe.old": "MZ-old", "wintun.dll": "dll"} {
		b, err := os.ReadFile(filepath.Join(target, name))
		if err != nil || string(b) != want {
			t.Fatalf("%s: %q %v", name, b, err)
		}
	}
	Cleanup(target)
	if _, err := os.Stat(filepath.Join(target, "CrossWay.exe.old")); !os.IsNotExist(err) {
		t.Fatal("old file not cleaned")
	}
}

func TestBadChecksumRejected(t *testing.T) {
	srv := server(t, []byte("MZ"), "0000")
	r, err := Latest(context.Background(), srv.URL+"/releases", "0.1.1")
	if err != nil || r == nil {
		t.Fatal(err)
	}
	if _, err := Download(context.Background(), r, t.TempDir(), nil); err == nil {
		t.Fatal("bad checksum accepted")
	}
}

func TestFinishRollsBack(t *testing.T) {
	data, inst := t.TempDir(), t.TempDir()
	os.WriteFile(filepath.Join(inst, "xray-svc.exe"), []byte("new"), 0o644)
	os.WriteFile(filepath.Join(inst, "xray-svc.exe.old"), []byte("old"), 0o644)
	os.WriteFile(filepath.Join(inst, "wintun.dll"), []byte("dll"), 0o644) // не менялся
	WritePending(data, Pending{From: "0.3.0", To: "0.4.0"})
	var stopped, started int
	err := Finish(data, inst, 1500*time.Millisecond, nil,
		func(context.Context) (string, error) { return "", errors.New("pipe not found") },
		func() error { stopped++; return nil }, func() error { started++; return nil })
	if err == nil || stopped != 1 || started != 1 {
		t.Fatal(err, stopped, started)
	}
	if b, _ := os.ReadFile(filepath.Join(inst, "xray-svc.exe")); string(b) != "old" {
		t.Fatalf("not rolled back: %s", b)
	}
	if b, _ := os.ReadFile(filepath.Join(inst, "wintun.dll")); string(b) != "dll" {
		t.Fatal("untouched file changed")
	}
	f := ReadFailed(data)
	if f == nil || f.To != "0.4.0" || !strings.Contains(f.Reason, "pipe not found") || ReadPending(data) != nil {
		t.Fatalf("%+v", f)
	}
	Cleanup(inst)
	if _, err := os.Stat(filepath.Join(inst, "xray-svc.exe.failed")); !os.IsNotExist(err) {
		t.Fatal("failed file not cleaned")
	}
}

func TestFinishOK(t *testing.T) {
	data, inst := t.TempDir(), t.TempDir()
	os.WriteFile(filepath.Join(inst, "xray-svc.exe"), []byte("new"), 0o644)
	os.WriteFile(filepath.Join(inst, "xray-svc.exe.old"), []byte("old"), 0o644)
	WritePending(data, Pending{From: "0.3.0", To: "0.4.0"})
	calls := 0
	err := Finish(data, inst, 5*time.Second, nil, func(context.Context) (string, error) {
		calls++
		if calls < 2 {
			return "0.3.0", nil // старая ещё отвечает
		}
		return "0.4.0", nil
	}, nil, nil)
	if err != nil || ReadPending(data) != nil || ReadFailed(data) != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(inst, "xray-svc.exe")); string(b) != "new" {
		t.Fatal("rolled back without reason")
	}
	// Без pending (обычный перезапуск) ничего не проверяем
	if Finish(data, inst, time.Second, nil, nil, nil, nil) != nil {
		t.Fatal()
	}
}
