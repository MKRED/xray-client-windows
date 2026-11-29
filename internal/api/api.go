// Package api — типы, общие для службы и окна. Не тянет ядро Xray,
// чтобы окно оставалось лёгким.
package api

import (
	"time"

	"github.com/mkred/xray-client-windows/internal/xconf"
)

// Settings — настройки службы, хранятся в settings.json.
type Settings struct {
	Subscription   string          `json:"subscription"`
	Links          []string        `json:"links"`
	SubUpdateHours int             `json:"subUpdateHours"` // 0 — не обновлять автоматически
	Tun            bool            `json:"tun"`
	ProxyPort      int             `json:"proxyPort"`
	Split          xconf.SplitMode `json:"split"`
	Apps           []string        `json:"apps"`
	BlockQuic      bool            `json:"blockQuic"`
	Verbose        bool            `json:"verbose"`
	AutoConnect    bool            `json:"autoConnect"` // подключаться при старте службы
	Selected       string          `json:"selected"`    // ключ выбранного сервера (links.Profile.Key)
}

// Defaults — настройки первого запуска.
func Defaults() Settings {
	return Settings{SubUpdateHours: 6, Tun: true, ProxyPort: 10808, Split: xconf.SplitAll, BlockQuic: true, Apps: []string{}, Links: []string{}}
}

// Normalize исправляет недопустимые значения.
func (s *Settings) Normalize() {
	if s.Apps == nil {
		s.Apps = []string{}
	}
	if s.Links == nil {
		s.Links = []string{}
	}
	switch s.Split {
	case xconf.SplitAll, xconf.SplitOnly, xconf.SplitExcept:
	default:
		s.Split = xconf.SplitAll
	}
	if s.ProxyPort <= 0 || s.ProxyPort > 65535 {
		s.ProxyPort = 10808
	}
	if s.SubUpdateHours < 0 {
		s.SubUpdateHours = 0
	}
}

// Server — сервер для окна.
type Server struct {
	Tag      string `json:"tag"`
	Name     string `json:"name"`
	Protocol string `json:"protocol"`
	Network  string `json:"network"`
	Security string `json:"security"`
	Address  string `json:"address"`
	PingMs   int    `json:"pingMs"` // 0 — не проверялся, -1 — недоступен
	Up       int64  `json:"up"`
	Down     int64  `json:"down"`
}

// Status — состояние для главного экрана.
type Status struct {
	Version   string    `json:"version"`
	State     string    `json:"state"` // off, connecting, on, error
	Error     string    `json:"error,omitempty"`
	UptimeSec int64     `json:"uptimeSec"`
	Current   string    `json:"current"`
	Servers   []Server  `json:"servers"`
	Up        int64     `json:"up"`
	Down      int64     `json:"down"`
	SubAt     time.Time `json:"subAt"`
	SubError  string    `json:"subError,omitempty"`
	Settings  Settings  `json:"settings"`
	Elevated  bool      `json:"elevated"`
	Update    Update    `json:"update"`
}

// Update — состояние обновления программы.
type Update struct {
	// idle, checking, downloading, ready (скачано и проверено, ждёт решения),
	// installing, error
	State     string    `json:"state"`
	Stage     string    `json:"stage,omitempty"` // downloading: download, verify; installing: install, restart
	Progress  int       `json:"progress"`        // 0–100, скачивание
	Version   string    `json:"version,omitempty"`
	Notes     string    `json:"notes,omitempty"`
	Page      string    `json:"page,omitempty"`
	Dismissed bool      `json:"dismissed,omitempty"` // человек нажал «Отменить» для этой версии
	Error     string    `json:"error,omitempty"`
	CheckedAt time.Time `json:"checkedAt"`
}
