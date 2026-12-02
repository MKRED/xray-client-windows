package xconf

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mkred/xray-client-windows/internal/links"
)

var updateGolden = flag.Bool("update-golden", false, "перезаписать testdata/old_modes.json")

// Старые режимы (без маршрутов) должны давать ядру ровно тот же конфиг, что и до режима
// «Маршруты». Образец снят с версии 0.5.1.
func TestOldModesConfigUnchanged(t *testing.T) {
	p, err := links.Parse("ss://YWVzLTEyOC1nY206cGFzcw@1.2.3.4:8388#ss")
	if err != nil {
		t.Fatal(err)
	}
	servers := map[string]links.Profile{ServerTag(1): p, ServerTag(2): p}
	got := map[string]any{}
	apps := []string{"putty.exe", "chrome.exe"}
	for _, mode := range []SplitMode{SplitAll, SplitOnly, SplitExcept} {
		for _, ru := range []bool{false, true} {
			for _, tun := range []bool{false, true} {
				o := Options{Tun: tun, ProxyPort: 10808, Split: mode, Apps: apps, BlockQuic: true, BypassRu: ru}
				got[fmt.Sprintf("%s ru=%v tun=%v", mode, ru, tun)] = Full(o, servers)
			}
		}
	}
	raw, _ := json.MarshalIndent(got, "", " ")
	path := filepath.Join("testdata", "old_modes.json")
	if *updateGolden {
		if err := os.WriteFile(path, raw, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	// git на Windows может отдать файл с CRLF
	if strings.ReplaceAll(string(want), "\r\n", "\n") != string(raw) {
		os.WriteFile(filepath.Join(t.TempDir(), "got.json"), raw, 0o644)
		t.Fatal("конфиг старых режимов изменился: сравните с testdata/old_modes.json")
	}
}
