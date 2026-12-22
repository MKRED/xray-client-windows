package engine

import (
	"context"
	"sync"
	"sync/atomic"

	"github.com/xtls/xray-core/common"
	"github.com/xtls/xray-core/common/serial"
	"github.com/xtls/xray-core/common/session"
	"github.com/xtls/xray-core/features/outbound"
	"github.com/xtls/xray-core/features/routing"
	"github.com/xtls/xray-core/transport"
)

// У каждого балансировщика свой постоянный обработчик. В одном реальном
// исходящем могут работать несколько маршрутов, прямые исключения и пробы.
// Отменять можно только вызовы Dispatch этого маршрута.
type routeOutbound struct {
	tag    string
	mu     sync.Mutex
	target outbound.Handler
	active map[*routeSession]struct{}
}

func bindRoute(ohm outbound.Manager, router routing.Router, balancer string, target outbound.Handler) (*routeOutbound, error) {
	r := &routeOutbound{tag: "crossway-" + balancer, target: target}
	if err := ohm.AddHandler(context.Background(), r); err != nil {
		return nil, err
	}
	if err := router.(routing.BalancerOverrider).SetOverrideTarget(balancer, r.tag); err != nil {
		_ = ohm.RemoveHandler(context.Background(), r.tag)
		return nil, err
	}
	return r, nil
}

func (r *routeOutbound) Tag() string                        { return r.tag }
func (*routeOutbound) Start() error                         { return nil }
func (*routeOutbound) SenderSettings() *serial.TypedMessage { return nil }
func (*routeOutbound) ProxySettings() *serial.TypedMessage  { return nil }
func (r *routeOutbound) Close() error {
	r.switchTo(nil)
	return nil
}

func (r *routeOutbound) current() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.target == nil {
		return ""
	}
	return r.target.Tag()
}

// Closure относится ровно к одной смене цели. Завершение подтверждает
// сам Dispatch, когда реальный исходящий вернул управление после отмены.
type Closure struct {
	total  int32
	closed atomic.Int32
	done   chan struct{}
}

func (c *Closure) Total() int32          { return c.total }
func (c *Closure) Closed() int32         { return c.closed.Load() }
func (c *Closure) Done() <-chan struct{} { return c.done }

type routeSession struct {
	cancel  context.CancelFunc
	closing *Closure // защищено routeOutbound.mu
}

func (r *routeOutbound) switchTo(next outbound.Handler) *Closure {
	r.mu.Lock()
	if r.target == next {
		r.mu.Unlock()
		return nil
	}
	r.target = next
	return r.detachLocked()
}

// Вывод маршрута из правил сохраняет его цель на случай возврата.
func (r *routeOutbound) cancelActive() *Closure {
	r.mu.Lock()
	return r.detachLocked()
}

// Публикуем цель и отделяем прежние сеансы за одно взятие блокировки.
// После unlock переподключения уже попадают в новую группу.
func (r *routeOutbound) detachLocked() *Closure {
	old := r.active
	r.active = nil
	report := &Closure{total: int32(len(old)), done: make(chan struct{})}
	for s := range old {
		s.closing = report
	}
	r.mu.Unlock()
	for s := range old {
		s.cancel()
	}
	if len(old) == 0 {
		close(report.done)
	}
	return report
}

func (r *routeOutbound) Dispatch(ctx context.Context, link *transport.Link) {
	r.mu.Lock()
	h := r.target
	if h == nil {
		r.mu.Unlock()
		common.Interrupt(link.Writer)
		common.Interrupt(link.Reader)
		return
	}
	// Выбор выхода и регистрация неделимы относительно switchTo, включая
	// сеансы, для которых Xray ещё только устанавливает соединение.
	ctx, cancel := context.WithCancel(ctx)
	if r.active == nil {
		r.active = make(map[*routeSession]struct{})
	}
	s := &routeSession{cancel: cancel}
	r.active[s] = struct{}{}
	r.mu.Unlock()
	defer func() {
		r.mu.Lock()
		delete(r.active, s)
		report := s.closing
		r.mu.Unlock()
		cancel()
		if report != nil {
			if report.closed.Add(1) == report.total {
				close(report.done)
			}
		}
	}()
	obs := session.OutboundsFromContext(ctx)
	obs[len(obs)-1].Tag = h.Tag()
	h.Dispatch(ctx, link)
}
