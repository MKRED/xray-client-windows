package control

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"time"
)

// Статистика проверок по часам, как PingBucket в Android-версии. Нужна блоку
// «Самые стабильные»; хранится в stats.json.

const statsDays = 7

type pingBucket struct {
	Hour     int64 `json:"hour"` // начало часа, unix-секунды
	OK       int   `json:"ok"`
	Fail     int   `json:"fail"`
	SumDelay int64 `json:"sumDelay"` // мс, по успешным
}

func (c *Controller) statsPath() string { return filepath.Join(c.dir, "stats.json") }

func (c *Controller) loadStats() {
	raw, err := os.ReadFile(c.statsPath())
	if err != nil {
		return
	}
	var m map[string][]pingBucket
	if json.Unmarshal(raw, &m) == nil {
		c.stats = m
	}
}

// saveStats пишет статистику на диск (после проверки всех серверов и при остановке).
func (c *Controller) saveStats() {
	c.mu.Lock()
	raw, err := json.Marshal(c.stats)
	c.mu.Unlock()
	if err != nil {
		return
	}
	tmp := c.statsPath() + ".tmp"
	if os.WriteFile(tmp, raw, 0o600) == nil {
		os.Rename(tmp, c.statsPath())
	}
}

// recordPingLocked учитывает проверку сервера id (по id профиля): ms > 0 — ответил.
func (c *Controller) recordPingLocked(id string, ms int, now time.Time) {
	hour := now.Truncate(time.Hour).Unix()
	list := c.stats[id]
	if n := len(list); n == 0 || list[n-1].Hour != hour {
		list = append(list, pingBucket{Hour: hour})
	}
	b := &list[len(list)-1]
	if ms > 0 {
		b.OK++
		b.SumDelay += int64(ms)
	} else {
		b.Fail++
	}
	cut := now.Add(-statsDays * 24 * time.Hour).Unix()
	for len(list) > 0 && list[0].Hour < cut {
		list = list[1:]
	}
	c.stats[id] = list
}

// mostStableLocked — топ-n из ids по доступности за 24 ч (при равенстве — по среднему
// пингу). Нужно хотя бы 3 проверки сервера.
func (c *Controller) mostStableLocked(ids []string, n int, now time.Time) []string {
	since := now.Add(-24 * time.Hour).Unix()
	type row struct {
		id    string
		ratio float64
		avg   int64
	}
	var rows []row
	for _, id := range ids {
		ok, fail, sum := 0, 0, int64(0)
		for _, b := range c.stats[id] {
			if b.Hour >= since {
				ok, fail, sum = ok+b.OK, fail+b.Fail, sum+b.SumDelay
			}
		}
		if ok+fail < 3 {
			continue
		}
		avg := int64(1 << 62)
		if ok > 0 {
			avg = sum / int64(ok)
		}
		rows = append(rows, row{id, float64(ok) / float64(ok+fail), avg})
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].ratio != rows[j].ratio {
			return rows[i].ratio > rows[j].ratio
		}
		return rows[i].avg < rows[j].avg
	})
	var out []string
	for i := 0; i < len(rows) && i < n; i++ {
		out = append(out, rows[i].id)
	}
	return out
}
