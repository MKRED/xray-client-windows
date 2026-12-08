package update

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func server(t *testing.T, fileData []byte, sum string) *httptest.Server {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/releases":
			fmt.Fprintf(w, `[
			 {"tag_name":"v0.3.0","draft":true,"assets":[]},
			 {"tag_name":"v0.2.0","body":"новое","html_url":"https://example/v0.2.0","assets":[
			   {"name":"xray-client-0.2.0-windows-amd64.zip","browser_download_url":"%[1]s/old"},
			   {"name":"CrossWay-0.2.0-windows-amd64.msi","browser_download_url":"%[1]s/msi"},
			   {"name":"checksums.txt","browser_download_url":"%[1]s/sums"}]},
			 {"tag_name":"v0.1.5","assets":[
			   {"name":"CrossWay-0.1.5-windows-amd64.msi","browser_download_url":"%[1]s/msi"},
			   {"name":"checksums.txt","browser_download_url":"%[1]s/sums"}]},
			 {"tag_name":"v0.10.0","assets":[]}
			]`, srv.URL)
		case "/msi":
			w.Write(fileData)
		case "/sums":
			fmt.Fprintf(w, "abc  xray-client-0.2.0-windows-amd64.zip\n%s  CrossWay-0.2.0-windows-amd64.msi\n", sum)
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

func TestDownload(t *testing.T) {
	data := append(append([]byte{}, msiMagic...), "new"...)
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
	b, err := os.ReadFile(staged)
	if err != nil || !bytes.Equal(b, data) || filepath.Base(staged) != "CrossWay.msi" {
		t.Fatalf("staged %s: %v", staged, err)
	}
}

func TestNotMSIRejected(t *testing.T) {
	data := []byte("MZ-exe")
	h := sha256.Sum256(data)
	srv := server(t, data, hex.EncodeToString(h[:]))
	r, _ := Latest(context.Background(), srv.URL+"/releases", "0.1.1")
	if _, err := Download(context.Background(), r, t.TempDir(), nil); err == nil {
		t.Fatal("exe accepted as msi")
	}
}

func TestBadChecksumRejected(t *testing.T) {
	srv := server(t, msiMagic, "0000")
	r, err := Latest(context.Background(), srv.URL+"/releases", "0.1.1")
	if err != nil || r == nil {
		t.Fatal(err)
	}
	if _, err := Download(context.Background(), r, t.TempDir(), nil); err == nil {
		t.Fatal("bad checksum accepted")
	}
}
