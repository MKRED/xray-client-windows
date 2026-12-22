package engine

import (
	"bytes"
	"context"
	"io"
	"net"
	"testing"
	"time"

	xnet "github.com/xtls/xray-core/common/net"
	"github.com/xtls/xray-core/common/session"
	"github.com/xtls/xray-core/core"
	"github.com/xtls/xray-core/features/outbound"
	"github.com/xtls/xray-core/features/routing"
	"github.com/xtls/xray-core/transport"
)

// Один прямой выход одновременно обслуживает два маршрута и явное
// исключение. Проверяем настоящие UDP-пакеты через диспетчер Xray.
func TestRouteUDPIsolation(t *testing.T) {
	srv, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	go func() {
		data := make([]byte, 256)
		for {
			n, addr, err := srv.ReadFrom(data)
			if err != nil {
				return
			}
			_, _ = srv.WriteTo(data[:n], addr)
		}
	}()
	const config = `{
        "log":{"loglevel":"none"},
        "outbounds":[{"tag":"direct","protocol":"freedom"},{"tag":"new","protocol":"freedom"}],
        "routing":{"balancers":[{"tag":"a","selector":["direct"]},{"tag":"b","selector":["direct"]}],
        "rules":[{"inboundTag":["one"],"balancerTag":"a"},{"inboundTag":["two"],"balancerTag":"b"},
                 {"inboundTag":["bypass"],"outboundTag":"direct"}]}
    }`
	cfg, err := core.LoadConfig("json", bytes.NewBufferString(config))
	if err != nil {
		t.Fatal(err)
	}
	inst, err := core.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer inst.Close()
	m := inst.GetFeature(outbound.ManagerType()).(outbound.Manager)
	router := inst.GetFeature(routing.RouterType()).(routing.Router)
	a, err := bindRoute(m, router, "a", m.GetHandler("direct"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := bindRoute(m, router, "b", m.GetHandler("direct")); err != nil {
		t.Fatal(err)
	}
	if err := inst.Start(); err != nil {
		t.Fatal(err)
	}
	dest := xnet.DestinationFromAddr(srv.LocalAddr())
	dial := func(tag string) net.Conn {
		ctx := session.ContextWithInbound(t.Context(), &session.Inbound{Tag: tag})
		c, err := core.Dial(ctx, inst, dest)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		return c
	}
	// У виртуального net.Conn Xray нет рабочих дедлайнов.
	read := func(c net.Conn, want bool) {
		t.Helper()
		ch := make(chan error, 1)
		go func() {
			b := make([]byte, 32)
			n, err := c.Read(b)
			if err == nil && string(b[:n]) != "hello" {
				err = io.ErrUnexpectedEOF
			}
			ch <- err
		}()
		select {
		case err := <-ch:
			if want && err != nil || !want && err != io.EOF && err != io.ErrClosedPipe {
				t.Fatalf("expected echo=%v, err=%v", want, err)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("UDP timeout")
		}
	}
	echo := func(c net.Conn) {
		t.Helper()
		if _, err := c.Write([]byte("hello")); err != nil {
			t.Fatal(err)
		}
		read(c, true)
	}
	old, other, bypass := dial("one"), dial("two"), dial("bypass")
	echo(old)
	echo(other)
	echo(bypass)
	if a.switchTo(m.GetHandler("direct")) != nil {
		t.Fatal("same target produced a switch")
	}
	echo(old)
	report := a.switchTo(m.GetHandler("new"))
	read(old, false)
	requireClosure(t, report, 1)
	echo(dial("one"))
	echo(other)
	echo(bypass)
}

func requireClosure(t *testing.T, report *Closure, want int32) {
	t.Helper()
	if report == nil {
		t.Fatal("missing closure report")
	}
	deadline := time.Now().Add(2 * time.Second)
	for report.Closed() < want && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if report.Total() != want || report.Closed() != want {
		t.Fatalf("closed %d of %d, want %d", report.Closed(), report.Total(), want)
	}
}

// Позволяет завершить Dispatch позже, чем обработчик получил отмену.
type delayedOutbound struct {
	outbound.Handler
	tag                         string
	entered, cancelled, release chan struct{}
}

func (d *delayedOutbound) Tag() string { return d.tag }
func (d *delayedOutbound) Dispatch(ctx context.Context, _ *transport.Link) {
	close(d.entered)
	<-ctx.Done()
	close(d.cancelled)
	<-d.release
}
func TestRouteRapidSwitchCounts(t *testing.T) {
	a := &delayedOutbound{nil, "a", make(chan struct{}), make(chan struct{}), make(chan struct{})}
	b := &delayedOutbound{nil, "b", make(chan struct{}), make(chan struct{}), make(chan struct{})}
	r := &routeOutbound{target: a}
	switchOne := func(from, to *delayedOutbound) *Closure {
		ctx := session.ContextWithOutbounds(t.Context(), []*session.Outbound{{}})
		go r.Dispatch(ctx, &transport.Link{})
		select {
		case <-from.entered:
		case <-time.After(time.Second):
			t.Fatal("Dispatch not started")
		}
		report := r.switchTo(to)
		select {
		case <-from.cancelled:
		case <-time.After(time.Second):
			t.Fatal("not cancelled")
		}
		if r.current() != to.tag || report == nil || report.Total() != 1 || report.Closed() != 0 {
			t.Fatal("cancellation counted before Dispatch returned")
		}
		return report
	}
	first := switchOne(a, b)
	second := switchOne(b, a)
	close(b.release)
	requireClosure(t, second, 1)
	if first.Closed() != 0 {
		t.Fatal("wrong switch updated")
	}
	close(a.release)
	requireClosure(t, first, 1)
	requireClosure(t, r.switchTo(b), 0)
}
