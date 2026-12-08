package update

import (
	"reflect"
	"testing"
)

func TestCleanNotes(t *testing.T) {
	body := "## What's Changed\n* 0.6.9: TUN отбрасывает обманки (tcp_ts) (#31) by @MKRED in https://github.com/MKRED/xray-client-windows/pull/31\n" +
		"* Один exe вместо трёх файлов by @MKRED in https://github.com/MKRED/xray-client-windows/pull/32\n\n" +
		"**Full Changelog**: https://github.com/MKRED/xray-client-windows/compare/v0.6.9...v0.7.0"
	got := CleanNotes(body)
	want := []string{"TUN отбрасывает обманки (tcp_ts)", "Один exe вместо трёх файлов"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q", got)
	}
}
