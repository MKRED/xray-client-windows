package control

import (
	"errors"
	"log/slog"
	"net"
	"time"
)

// Сразу после включения компьютера или выхода из сна сети ещё нет: имена не находятся
// («no such host»), соединения не открываются. Подписки и проверка обновлений тогда
// повторяются скоро (через 1, 2, 4… минуты, до 30), а не через свои обычные часы,
// и в лог это идёт как сведение. Предупреждение — только когда шаг дошёл до 30 минут:
// сети так долго нет или сервер не открывает соединения.

const (
	offlineFirst = time.Minute
	offlineMax   = 30 * time.Minute
)

// offline сообщает, что ошибка — от отсутствия сети, а не от самого сервера.
func offline(err error) bool {
	var dns *net.DNSError
	if errors.As(err, &dns) {
		// «no such host» без сети и при живой сети неотличимы; домен подписки или GitHub
		// на деле есть, так что это почти всегда сеть
		return true
	}
	var op *net.OpError
	return errors.As(err, &op) && op.Op == "dial"
}

// backoff — сколько ждать до следующей попытки после того, как попытка через prev не удалась.
func backoff(prev time.Duration) time.Duration {
	if prev <= 0 {
		return offlineFirst
	}
	return min(prev*2, offlineMax)
}

// offlineLevel — уровень записи в лог о попытке без сети с шагом step.
func offlineLevel(step time.Duration) slog.Level {
	if step >= offlineMax {
		return slog.LevelWarn
	}
	return slog.LevelInfo
}
