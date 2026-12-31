package profile

import (
	"context"
	"sync"
	"time"

	"github.com/xtls/xray-core/app/observatory"
	"github.com/xtls/xray-core/common"
	"github.com/xtls/xray-core/common/buf"
	"github.com/xtls/xray-core/features/extension"
	"github.com/xtls/xray-core/features/outbound"
	"github.com/xtls/xray-core/transport"
	"google.golang.org/protobuf/proto"
)

// Feed Xray's own leastPing/leastLoad strategies from real exchanges, without
// making background requests to URLs supplied by an untrusted subscription.
type observer struct{}
type profileKey struct{}

func (observer) Type() any    { return extension.ObservatoryType() }
func (observer) Start() error { return nil }
func (observer) Close() error { return nil }
func (observer) GetObservation(ctx context.Context) (proto.Message, error) {
	result := &observatory.ObservationResult{}
	if g, _ := ctx.Value(profileKey{}).(*group); g != nil {
		now := time.Now()
		for _, m := range g.members {
			result.Status = append(result.Status, m.status(now))
		}
	}
	return result, nil
}

type member struct {
	outbound.Handler
	tag     string
	mu      sync.Mutex
	updated time.Time
	delay   int64
}

func (m *member) Tag() string { return m.tag }

func (m *member) status(now time.Time) *observatory.OutboundStatus {
	m.mu.Lock()
	defer m.mu.Unlock()
	d := m.delay
	// Give unsampled nodes a turn. Retry failed nodes after a short cooldown.
	if age := now.Sub(m.updated); age > 5*time.Minute || d < 0 && age > 30*time.Second {
		d = 0
	}
	return &observatory.OutboundStatus{OutboundTag: m.tag, Alive: d >= 0, Delay: d}
}

func (m *member) record(d int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.delay = d
	m.updated = time.Now()
}

func (m *member) Dispatch(ctx context.Context, link *transport.Link) {
	w := &responseWriter{Writer: link.Writer, member: m, start: time.Now()}
	m.Handler.Dispatch(ctx, &transport.Link{Reader: link.Reader, Writer: w})
	if ctx.Err() == nil {
		w.once.Do(func() { m.record(-1) })
	}
}

type responseWriter struct {
	buf.Writer
	member *member
	once   sync.Once
	start  time.Time
}

func (w *responseWriter) WriteMultiBuffer(b buf.MultiBuffer) error {
	if len(b) > 0 {
		w.once.Do(func() { w.member.record(max(1, time.Since(w.start).Milliseconds())) })
	}
	return w.Writer.WriteMultiBuffer(b)
}
func (w *responseWriter) Close() error { return common.Close(w.Writer) }
func (w *responseWriter) Interrupt()   { common.Interrupt(w.Writer) }
