package control

import (
	"context"
	"errors"
	"fmt"
	"net"
	"testing"
	"time"

	"github.com/mkred/xray-client-windows/internal/api"
)

func TestOffline(t *testing.T) {
	dns := &net.DNSError{Err: "no such host", Name: "zango.shop", IsNotFound: true}
	if !offline(fmt.Errorf("Get: %w", dns)) {
		t.Fatal("no such host — это отсутствие сети")
	}
	if !offline(&net.OpError{Op: "dial", Err: errors.New("network is unreachable")}) {
		t.Fatal("ошибка dial — это отсутствие сети")
	}
	if offline(errors.New("HTTP 404")) {
		t.Fatal("ответ сервера — не отсутствие сети")
	}
	if backoff(0) != time.Minute || backoff(time.Minute) != 2*time.Minute || backoff(20*time.Minute) != 30*time.Minute {
		t.Fatal("шаги повтора: 1, 2, 4… минуты, не больше 30")
	}
}

// Без сети (здесь — закрытый порт, ошибка dial) подписка повторяется через минуту, а не через SubUpdateHours.
func TestSubscriptionRetriesWhenOffline(t *testing.T) {
	c := New(t.TempDir(), "test", false)
	c.s.SubUpdateHours = 6
	c.s.Subscriptions = []api.Subscription{{ID: "s1", Name: "s1", URL: "http://127.0.0.1:1/sub", Enabled: true, UpdatedAt: time.Now()}}
	if _, err := c.refreshOne(context.Background(), "s1"); err == nil {
		t.Fatal("ждали ошибку")
	}
	at, ok := c.retryAt["s1"]
	if !ok || time.Until(at) > time.Minute+time.Second {
		t.Fatalf("повтор не назначен через минуту: %v %v", ok, time.Until(at))
	}
	// Пришло время повтора: refreshDue берёт подписку, хотя 6 часов не прошло
	c.retryAt["s1"] = time.Now().Add(-time.Second)
	c.refreshDue()
	if c.retryStep["s1"] != 2*time.Minute {
		t.Fatalf("второй шаг повтора должен быть 2 минуты, а не %v", c.retryStep["s1"])
	}
}
