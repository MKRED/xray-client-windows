// Package api — типы, общие для службы и окна. Не тянет ядро Xray,
// чтобы окно оставалось лёгким.
package api

import (
	"crypto/rand"
	"encoding/hex"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/mkred/xray-client-windows/internal/xconf"
)

// Settings — настройки службы, хранятся в settings.json.
type Settings struct {
	// Источники серверов. Окно меняет их отдельными методами (addSubscription и т.д.),
	// saveSettings их не трогает.
	Subscriptions []Subscription `json:"subscriptions"`
	Manual        []ManualServer `json:"manual"`
	Excluded      []string       `json:"excluded"` // id серверов, выключенных вручную

	SubUpdateHours int             `json:"subUpdateHours"` // 0 — не обновлять автоматически
	Tun            bool            `json:"tun"`
	ProxyPort      int             `json:"proxyPort"`
	ProxyOff       bool            `json:"proxyOff"`  // локальный прокси выключен (порт помнится)
	ProxyAuth      bool            `json:"proxyAuth"` // спрашивать логин и пароль
	ProxyUser      string          `json:"proxyUser"`
	ProxyPass      string          `json:"proxyPass"`
	Split          xconf.SplitMode `json:"split"`
	Apps           []string        `json:"apps"`
	BlockQuic      bool            `json:"blockQuic"`
	LanDirect      bool            `json:"lanDirect"` // локальная сеть мимо TUN, меняется на лету
	Verbose        bool            `json:"verbose"`
	AutoConnect    bool            `json:"autoConnect"` // подключаться при старте службы
	// Проверять и скачивать обновления через VPN (текущий сервер). Выключено — напрямую,
	// мимо VPN, даже если TUN включён.
	UpdateViaVPN bool   `json:"updateViaVpn"`
	UpdateRoute  string `json:"updateRoute,omitempty"` // пусто — маршрут обновлений ещё не выбран
	Selected     string `json:"selected"`              // id выбранного вручную сервера

	// Выбор сервера, как в Android-версии: fastest — самый быстрый из рабочих,
	// priority — первый блок с рабочим сервером, manual — Selected. Меняется методом setMode.
	Mode             string  `json:"mode"`
	CheckSec         int     `json:"checkSec"`         // как часто проверять текущий сервер, с (не меньше 10)
	Blocks           []Block `json:"blocks"`           // блоки режима «Приоритет» сверху вниз
	PriorityFallback string  `json:"priorityFallback"` // если ни в одном блоке нет рабочего сервера

	// Режим «Маршруты»: у каждой группы программ свои блоки серверов. Остальные программы TUN
	// идут напрямую (RouteDirect) или как маршрут с id RestRoute, остальные клиенты локального
	// прокси — как ProxyRoute. «Программы через VPN» (Split/Apps) в этом режиме не действуют.
	Routes     []Route `json:"routes"`
	RestRoute  string  `json:"restRoute"`
	ProxyRoute string  `json:"proxyRoute"` // пусто — как первый маршрут: прокси всегда шёл через VPN

	// Российские сайты напрямую, мимо VPN. Меняется методом setBypassRu.
	BypassRu     bool      `json:"bypassRu"`
	GeoUpdatedAt time.Time `json:"geoUpdatedAt"` // когда скачаны базы ru-geoip/ru-geosite

	// Оценка серверов, как в Android-версии: latency — только пинг, quality — качество 0–100
	// (скорость 50 баллов, пинг 30, стабильность 20). Пороги шкалы настраиваются.
	Metric    string `json:"metric"`
	QSpeedMax int    `json:"qSpeedMax"` // Мбит/с — полный балл за скорость
	QPingFull int    `json:"qPingFull"` // мс и ниже — полный балл за пинг
	QPingZero int    `json:"qPingZero"` // мс и выше — ноль за пинг

	// Тест скорости: пакет 1, 5, 10 или 25 МБ с speed.cloudflare.com через сервер.
	SpeedTestMb int `json:"speedTestMb"`
	// Автопроверка текущего сервера (только «Качество»): медленно или «заморозка» — уйти
	// на другой, не трогая TUN. SlowMbps — порог «медленно»: 1, 2, 5 или 10.
	AutoCheck bool `json:"autoCheck"`
	SlowMbps  int  `json:"slowMbps"`
	// Плановая проверка скорости всех серверов раз в SweepHours (3, 6, 9, 12), чтобы
	// оценка оставалась полной. Только «Качество», только при простое.
	Sweep       bool      `json:"sweep"`
	SweepHours  int       `json:"sweepHours"`
	SweepLastAt time.Time `json:"sweepLastAt"`

	// До 0.2.3: одна подписка и список ссылок. Переносятся в Subscriptions и Manual.
	LegacySubscription string   `json:"subscription,omitempty"`
	LegacyLinks        []string `json:"links,omitempty"`
	LegacyMigrated     bool     `json:"-"` // Normalize перенёс старые поля, файл надо пересохранить
}

// Subscription — подписка, как в Android-версии.
type Subscription struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	URL     string   `json:"url"`
	Enabled bool     `json:"enabled"` // выключенная обновляется, но её серверы не используются
	Exclude []string `json:"exclude"` // серверы с любым из этих слов в названии не используются

	UpdatedAt time.Time `json:"updatedAt"`
	Info      *SubInfo  `json:"info,omitempty"`
	Error     string    `json:"error,omitempty"` // последнее обновление не удалось
	// NoSpeedTest — не тестировать скорость серверов подписки (тариф с лимитом трафика)
	NoSpeedTest bool `json:"noSpeedTest,omitempty"`
}

// SubInfo — сведения из заголовков подписки.
type SubInfo struct {
	Title    string `json:"title,omitempty"`
	Announce string `json:"announce,omitempty"`
	Upload   int64  `json:"upload"`
	Download int64  `json:"download"`
	Total    int64  `json:"total"`
	Expire   int64  `json:"expire"` // unix-время, 0 — не указано
}

// ManualServer — сервер, добавленный по ссылке.
type ManualServer struct {
	Link string `json:"link"`
	Name string `json:"name,omitempty"` // своё название
}

// Оценка серверов.
const (
	MetricLatency = "latency"
	MetricQuality = "quality"
)

// Режимы выбора сервера.
const (
	ModeFastest  = "fastest"
	ModePriority = "priority"
	ModeManual   = "manual"
	ModeRoutes   = "routes"
)

// Route — маршрут, как AppRoute в Android-версии: группа программ со своими блоками серверов.
// Блоки проверяются сверху вниз, как в «Приоритете». Если
// рабочих нет — Fallback. Одна программа — только в одном маршруте.
type Route struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Color string `json:"color"` // цвет полоски, #RRGGBB
	// Программы: имя (telegram.exe), полный путь или папка с \ на конце (C:\Games\ — все
	// программы из неё и вложенных папок).
	Apps     []string `json:"apps"`
	Blocks   []Block  `json:"blocks"`
	Fallback string   `json:"fallback"` // FallbackBlock или FallbackDirect
}

const (
	RouteDirect    = "direct" // RestRoute/ProxyRoute: напрямую, мимо VPN
	FallbackBlock  = "block"  // нет рабочих серверов — без интернета
	FallbackDirect = "direct" // нет рабочих серверов — напрямую
)

// ProxyRouteID — маршрут остальных клиентов локального прокси: id или RouteDirect.
func (s *Settings) ProxyRouteID() string {
	if s.ProxyRoute != "" {
		return s.ProxyRoute
	}
	if len(s.Routes) > 0 {
		return s.Routes[0].ID
	}
	return RouteDirect
}

// RouteState — маршрут глазами службы: на каком сервере он сейчас и что с его блоками.
type RouteState struct {
	ID       string       `json:"id"`
	Current  string       `json:"current"`  // id сервера; пусто — запасной вариант или VPN выключен
	Fallback bool         `json:"fallback"` // рабочих серверов нет, действует Fallback
	Blocks   []BlockState `json:"blocks"`
}

// Block — блок режима «Приоритет», как PriorityBlock в Android-версии. Блоки проверяются
// сверху вниз; берётся первый, где есть рабочий сервер, а внутри блока — самый быстрый.
// Когда подходящих серверов нет, используется запасное действие.
type Block struct {
	ID        string   `json:"id"`
	Type      string   `json:"type"`
	Sub       string   `json:"sub,omitempty"`       // id подписки: subKeywords, subscription, server
	Keywords  []string `json:"keywords"`            // subKeywords, allKeywords
	Server    string   `json:"server,omitempty"`    // id сервера: server
	TopN      int      `json:"topN,omitempty"`      // mostStable: 3, 5 или 10
	MaxPingMs int      `json:"maxPingMs,omitempty"` // 0 — без условия
}

// Виды блоков.
const (
	BlockSubKeywords  = "subKeywords"  // серверы подписки по словам
	BlockSubscription = "subscription" // вся подписка
	BlockServer       = "server"       // конкретный сервер
	BlockAllKeywords  = "allKeywords"  // по словам во всех подписках
	BlockMostStable   = "mostStable"   // топ-N по доступности за 24 ч
	BlockManual       = "manual"       // мои серверы (по ссылке)
	AnyBlock          = "any"          // зарезервированный id старого служебного блока
)

// BlockState — блок глазами службы: какие серверы в него входят и какие рабочие.
type BlockState struct {
	ID      string   `json:"id"`
	Title   string   `json:"title"`
	Status  string   `json:"status"`  // active, ok, noWorking, notTested, empty
	Servers []string `json:"servers"` // id подходящих серверов
	Working []string `json:"working"` // id рабочих, от быстрого к медленному
}

// Defaults — настройки первого запуска.
// Прогоняется через Normalize, чтобы при первом запуске (файла настроек ещё нет)
// числовые настройки — пакет теста скорости, порог «медленно», интервал обхода,
// пороги качества — сразу были со значениями по умолчанию, а не нулями.
func Defaults() Settings {
	s := Settings{Mode: ModeFastest, CheckSec: 30, Blocks: []Block{}, Routes: []Route{}, RestRoute: RouteDirect, SubUpdateHours: 6, Tun: true, ProxyPort: 10808, Split: xconf.SplitAll, BlockQuic: true,
		Apps: []string{}, Subscriptions: []Subscription{}, Manual: []ManualServer{}, Excluded: []string{}}
	s.Normalize()
	return s
}

// NewID — короткий случайный id подписки.
func NewID() string {
	b := make([]byte, 4)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// HostName — название подписки по умолчанию: хост из ссылки.
func HostName(raw string) string {
	if u, err := url.Parse(raw); err == nil && u.Hostname() != "" {
		return u.Hostname()
	}
	return "Подписка"
}

// Normalize исправляет недопустимые значения и переносит настройки старых версий.
func (s *Settings) Normalize() {
	if s.LegacySubscription != "" || len(s.LegacyLinks) > 0 {
		s.LegacyMigrated = true
	}
	if s.LegacySubscription != "" {
		s.Subscriptions = append(s.Subscriptions, Subscription{ID: NewID(), Name: HostName(s.LegacySubscription),
			URL: s.LegacySubscription, Enabled: true})
		s.LegacySubscription = ""
	}
	for _, l := range s.LegacyLinks {
		if l = strings.TrimSpace(l); l != "" {
			s.Manual = append(s.Manual, ManualServer{Link: l})
		}
	}
	s.LegacyLinks = nil
	if s.Apps == nil {
		s.Apps = []string{}
	}
	if s.Subscriptions == nil {
		s.Subscriptions = []Subscription{}
	}
	for i := range s.Subscriptions {
		if s.Subscriptions[i].Exclude == nil {
			s.Subscriptions[i].Exclude = []string{}
		}
	}
	if s.Manual == nil {
		s.Manual = []ManualServer{}
	}
	if s.Excluded == nil {
		s.Excluded = []string{}
	}
	switch s.Split {
	case xconf.SplitAll, xconf.SplitOnly, xconf.SplitExcept:
	default:
		s.Split = xconf.SplitAll
	}
	if s.ProxyPort <= 0 || s.ProxyPort > 65535 {
		s.ProxyPort = 10808
	}
	s.ProxyUser = strings.TrimSpace(s.ProxyUser)
	if s.SubUpdateHours < 0 {
		s.SubUpdateHours = 0
	}
	if s.PriorityFallback != FallbackDirect {
		s.PriorityFallback = FallbackBlock
	}
	if s.Blocks == nil {
		s.Blocks = []Block{}
	}
	for i := range s.Blocks {
		if s.Blocks[i].Keywords == nil {
			s.Blocks[i].Keywords = []string{}
		}
	}
	if s.Routes == nil {
		s.Routes = []Route{}
	}
	ids := map[string]bool{}
	for i := range s.Routes {
		r := &s.Routes[i]
		if r.ID == "" || ids[r.ID] {
			r.ID = NewID()
		}
		ids[r.ID] = true
		if r.Apps == nil {
			r.Apps = []string{}
		}
		if r.Blocks == nil {
			r.Blocks = []Block{}
		}
		for j := range r.Blocks {
			if r.Blocks[j].ID == "" {
				r.Blocks[j].ID = NewID()
			}
			if r.Blocks[j].Keywords == nil {
				r.Blocks[j].Keywords = []string{}
			}
		}
		if r.Fallback != FallbackDirect {
			r.Fallback = FallbackBlock
		}
	}
	if !ids[s.RestRoute] {
		s.RestRoute = RouteDirect
	}
	if !ids[s.UpdateRoute] {
		s.UpdateRoute = ""
	}
	if !ids[s.ProxyRoute] && s.ProxyRoute != RouteDirect {
		s.ProxyRoute = "" // как первый маршрут (см. ProxyRouteID)
	}
	switch s.Mode {
	case ModeFastest, ModePriority, ModeManual, ModeRoutes:
	default:
		// До 0.3 режима не было: кто выбрал сервер сам, остаётся на нём
		s.Mode = ModeFastest
		if s.Selected != "" {
			s.Mode = ModeManual
		}
	}
	if s.CheckSec == 0 {
		s.CheckSec = 30
	}
	s.CheckSec = max(s.CheckSec, 10)
	if s.Metric != MetricQuality {
		s.Metric = MetricLatency
	}
	if s.QSpeedMax == 0 {
		s.QSpeedMax = 50
	}
	s.QSpeedMax = min(max(s.QSpeedMax, 10), 500)
	if s.QPingFull == 0 {
		s.QPingFull = 50
	}
	s.QPingFull = min(max(s.QPingFull, 10), 300)
	if s.QPingZero == 0 {
		s.QPingZero = 500
	}
	s.QPingZero = min(max(s.QPingZero, s.QPingFull+50), 2000)
	s.SpeedTestMb = oneOf(s.SpeedTestMb, 5, 1, 5, 10, 25)
	s.SlowMbps = oneOf(s.SlowMbps, 5, 1, 2, 5, 10)
	s.SweepHours = oneOf(s.SweepHours, 6, 3, 6, 9, 12)
}

func oneOf(v, def int, allowed ...int) int {
	for _, a := range allowed {
		if v == a {
			return v
		}
	}
	return def
}

// Server — сервер для окна. Список содержит все серверы всех источников,
// в том числе выключенные (Off не пустой).
type Server struct {
	Nodes    int     `json:"jsonNodes,omitempty"`
	ID       string  `json:"id"`
	Source   string  `json:"source"`        // id подписки, "" — добавлен по ссылке
	Off      string  `json:"off,omitempty"` // почему не используется: sub, word:<слово>, manual
	Name     string  `json:"name"`
	Protocol string  `json:"protocol"`
	Network  string  `json:"network"`
	Security string  `json:"security"`
	Address  string  `json:"address"`
	Port     int     `json:"port"`
	SNI      string  `json:"sni,omitempty"`
	Finger   string  `json:"fingerprint,omitempty"`
	Path     string  `json:"path,omitempty"`
	Flow     string  `json:"flow,omitempty"`
	Method   string  `json:"method,omitempty"`
	Secret   string  `json:"secret"` // замаскирован
	PingMs   int     `json:"pingMs"` // 0 — не проверялся, -1 — недоступен
	Up       int64   `json:"up"`
	Down     int64   `json:"down"`
	Q        Quality `json:"q"`                  // качество; окно показывает его в режиме «Качество»
	NoSpeed  bool    `json:"noSpeed,omitempty"`  // тест скорости запрещён в подписке
	Checking bool    `json:"checking,omitempty"` // идёт проверка пинга по кнопке «Пинг»: окно крутит значок вместо пинга
}

// Quality — оценка сервера 0–100, как Quality.kt в Android-версии.
// Без замера скорости моложе суток оценка неполная (Complete=false, максимум 50).
type Quality struct {
	Score    int     `json:"score"`
	Complete bool    `json:"complete"`
	Mbps     float64 `json:"mbps"`   // последний удачный замер, 0 — не было
	At       int64   `json:"at"`     // когда был последний замер (удачный или нет), unix-мс, 0 — не было
	SizeMb   int     `json:"sizeMb"` // каким пакетом
	Uptime   int     `json:"uptime"` // % ответов за 24 ч, -1 — проверок не было
	SpeedPts int     `json:"speedPts"`
	PingPts  int     `json:"pingPts"`
	StabPts  int     `json:"stabPts"`
}

// SpeedRun — идущий тест скорости: серверы проверяются по одному.
type SpeedRun struct {
	Title   string   `json:"title"`
	IDs     []string `json:"ids"`
	Index   int      `json:"index"`
	Current string   `json:"current"` // id сервера, который качается сейчас
	Bytes   int64    `json:"bytes"`   // скачано с текущего
	Live    float64  `json:"live"`    // Мбит/с текущего, на лету
	Done    int64    `json:"done"`    // скачано с уже проверенных
	Planned int64    `json:"planned"` // всего по плану
	Sweep   bool     `json:"sweep"`   // плановая проверка: уступает, если человек начал качать
}

// AutoStatus — что делает автопроверка: ok, searching, network.
type AutoStatus struct {
	Kind string    `json:"kind"`
	Text string    `json:"text"`
	At   time.Time `json:"at"`
}

// QualityHist — история замеров для экрана «Качество»: по id сервера.
type QualityHist struct {
	Speeds map[string][]SpeedPoint `json:"speeds"` // старые сначала, до 30
	Pings  map[string][]int        `json:"pings"`  // последние 30 проверок, -1 — не ответил
}

// SpeedPoint — замер скорости: когда (unix-мс), Мбит/с (0 — не удалось), пакет МБ.
type SpeedPoint struct {
	At   int64   `json:"at"`
	Mbps float64 `json:"mbps"`
	Mb   int     `json:"mb"`
}

// Status — состояние для главного экрана.
type Status struct {
	Version          string       `json:"version"`
	State            string       `json:"state"` // off, connecting, on, error
	Error            string       `json:"error,omitempty"`
	UptimeSec        int64        `json:"uptimeSec"`
	Service          Service      `json:"service"` // сама служба: для «Настройки → Служба»
	Current          string       `json:"current"` // id сервера
	Servers          []Server     `json:"servers"`
	Up               int64        `json:"up"`
	Down             int64        `json:"down"`
	Settings         Settings     `json:"settings"`
	Elevated         bool         `json:"elevated"`
	Update           Update       `json:"update"`
	Checking         bool         `json:"checking"`         // идёт проверка всех серверов
	Switch           *Switch      `json:"switch,omitempty"` // последнее переключение сервера службой
	Geo              Geo          `json:"geo"`
	Blocks           []BlockState `json:"blocks"`                     // режим «Приоритет»
	PriorityFallback string       `json:"priorityFallback,omitempty"` // фактическая цель при отсутствии сервера
	Routes           []RouteState `json:"routes"`                     // режим «Маршруты», в порядке Settings.Routes
	// Stable — все включённые серверы с хотя бы 3 проверками за сутки, от самого стабильного.
	// Окно берёт первые N для превью блока «Самые стабильные» сразу при смене N.
	Stable []string    `json:"stable"`
	Speed  *SpeedRun   `json:"speed,omitempty"` // идёт тест скорости
	Auto   *AutoStatus `json:"auto,omitempty"`  // автопроверка текущего сервера
}

// Service — служба CrossWay: когда запущена и где хранит данные.
type Service struct {
	StartedAt time.Time `json:"startedAt"`
	DataDir   string    `json:"dataDir"`
}

// Switch — переключение сервера: когда, откуда, куда и почему.
type Switch struct {
	At     time.Time `json:"at"`
	From   string    `json:"from"` // названия серверов
	To     string    `json:"to"`
	Reason string    `json:"reason"`
}

// Geo — базы для обхода российских сайтов.
type Geo struct {
	Busy  bool   `json:"busy"`
	Error string `json:"error,omitempty"`
}

// Update — состояние обновления программы.
type Update struct {
	// idle, checking, downloading, ready (скачано и проверено, ждёт решения),
	// installing, error, cancelled (скачивание отменено человеком: само не начнётся
	// до перезапуска службы или кнопки «Проверить»)
	State     string    `json:"state"`
	Stage     string    `json:"stage,omitempty"` // downloading: download, verify; installing: install, restart
	Progress  int       `json:"progress"`        // 0–100, скачивание
	Version   string    `json:"version,omitempty"`
	Notes     string    `json:"notes,omitempty"`
	Page      string    `json:"page,omitempty"`
	Dismissed bool      `json:"dismissed,omitempty"` // человек нажал «Отменить» для этой версии
	Error     string    `json:"error,omitempty"`
	CheckedAt time.Time `json:"checkedAt"`
	// Обновление, которое не запустилось и было откачено: «0.4.0 не запустилась: …».
	// Эту версию служба больше не предлагает, ждёт следующую.
	Failed string `json:"failed,omitempty"`
}

// Виды переключений для экрана «Статистика», как SwitchKind в Android-версии.
const (
	SwitchConnect  = "connect"  // подключение
	SwitchFail     = "fail"     // текущий не отвечал
	SwitchFaster   = "faster"   // нашёлся заметно быстрее
	SwitchPriority = "priority" // правило блоков «Приоритета»
	SwitchSettings = "settings" // изменились режим, блоки или список серверов
	SwitchManual   = "manual"   // выбрали сервер сами
	SwitchSlow     = "slow"     // автопроверка: медленно
	SwitchFreeze   = "freeze"   // автопроверка: «заморозка», данные не идут
	SwitchNetwork  = "network"  // автопроверка: быстрее нет, похоже, проблема в сети (не переключение)
)

// ConnectionCount сохраняет снимок прогресса. Старые события не содержат его.
type ConnectionCount struct {
	Total  int32 `json:"total"`
	Closed int32 `json:"closed"`
}

// SwitchEvent — запись в истории переключений.
type SwitchEvent struct {
	Connections *ConnectionCount `json:"connections,omitempty"`
	At          time.Time        `json:"at"`
	From        string           `json:"from,omitempty"` // названия серверов
	To          string           `json:"to"`
	Kind        string           `json:"kind"`
	Reason      string           `json:"reason"`
}

// Stats — всё для экрана «Статистика». Окно спрашивает раз в секунду, пока экран открыт.
type Stats struct {
	On      bool                  `json:"on"`
	Speed   [][2]int64            `json:"speed"`   // байт/с за последние 60 с: [загрузка, отдача]
	Session [2]int64              `json:"session"` // за это подключение: [загрузка, отдача]
	Daily   map[string][2]int64   `json:"daily"`   // день 2006-01-02 → [загрузка, отдача]
	Periods map[string]StatPeriod `json:"periods"` // "24" и "168" часов: переключатель периода без запроса
	Ping    *StatPing             `json:"ping,omitempty"`
	// В режиме «Маршруты» вместо Ping: по строке на маршрут, в его порядке
	Pings  []StatPing    `json:"pings,omitempty"`
	Checks int           `json:"checkSec"`
	Switch []SwitchEvent `json:"switches"` // новые сверху
}

// StatPeriod — топ серверов по времени и доступность серверов за период.
type StatPeriod struct {
	Top      []StatUsage  `json:"top"`
	TotalSec int64        `json:"totalSec"`
	Servers  []StatUptime `json:"servers"`
}

type StatUsage struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Seconds int64  `json:"seconds"`
	Down    int64  `json:"down"`
	Up      int64  `json:"up"`
}

type StatUptime struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Uptime int    `json:"uptime"` // % успешных проверок
	AvgMs  int64  `json:"avgMs"`  // -1 — ни одной успешной
	Checks int    `json:"checks"`
}

// StatPing — последние проверки текущего сервера, мс (-1 — не ответил).
type StatPing struct {
	ID     string `json:"id"` // сервер; пусто — маршрут сейчас не на сервере
	Name   string `json:"name"`
	Points []int  `json:"points"`
	// Только в Pings: маршрут и куда он идёт без сервера (FallbackBlock/FallbackDirect)
	Route    string `json:"route,omitempty"`
	RouteID  string `json:"routeId,omitempty"`
	Color    string `json:"color,omitempty"`
	Fallback string `json:"fallback,omitempty"`
}

// LocalProxy — порт, логин и пароль локального прокси, как их открывает ядро: порт 0 —
// прокси выключен. Пока логин и пароль не вписаны оба, хотя бы по ProxyCredMin символов,
// прокси без них: многие программы не умеют пустой пароль, а логин без пароля ничего не защищает.
func (s Settings) LocalProxy() (port int, user, pass string) {
	if s.ProxyOff {
		return 0, "", ""
	}
	if s.ProxyAuth && ProxyCredOK(s.ProxyUser) && ProxyCredOK(s.ProxyPass) {
		return s.ProxyPort, s.ProxyUser, s.ProxyPass
	}
	return s.ProxyPort, "", ""
}

// ProxyCredMin — минимальная длина логина и пароля локального прокси.
const ProxyCredMin = 3

// ProxyCredOK — логин или пароль достаточной длины.
func ProxyCredOK(v string) bool { return utf8.RuneCountInString(v) >= ProxyCredMin }
