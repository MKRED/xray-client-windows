package api

import "testing"

// При первом запуске файла настроек нет — окно должно сразу видеть значения по умолчанию.
func TestDefaultsFilled(t *testing.T) {
	s := Defaults()
	if s.SpeedTestMb != 5 || s.SlowMbps != 5 || s.SweepHours != 6 || s.QSpeedMax != 50 || s.QPingFull != 50 || s.QPingZero != 500 || s.CheckSec != 30 {
		t.Fatalf("defaults not filled: %+v", s)
	}
	if s.Mode != ModeFastest || s.RestRoute != RouteDirect || s.ProxyPort != 10808 {
		t.Fatalf("defaults changed: %+v", s)
	}
}
