package engine

import (
	"context"
	"io"
	"net"
	"os"
	"runtime"
	"testing"
	"time"

	"github.com/xtls/xray-core/app/router"
	"github.com/xtls/xray-core/common/buf"
	xnet "github.com/xtls/xray-core/common/net"
	"github.com/xtls/xray-core/common/session"
	"github.com/xtls/xray-core/core"
	"github.com/xtls/xray-core/features/routing"
	"github.com/xtls/xray-core/features/routing/dns"
	rs "github.com/xtls/xray-core/features/routing/session"
	"github.com/xtls/xray-core/transport"
)

func TestProcessRulesOnTheFly(t *testing.T) {
	r := new(router.Router)
	if err := r.Init(t.Context(), &router.Config{}, nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if r.HasProcessRules() {
		t.Fatal("нет правил по приложениям")
	}
	rule := &router.RoutingRule{RuleTag: "app", Process: []string{"chatgpt.exe"}}
	if err := r.ReloadRules(&router.Config{Rule: []*router.RoutingRule{rule}}, true); err != nil {
		t.Fatal(err)
	}
	if !r.HasProcessRules() {
		t.Fatal("добавление программы не включило поиск процесса")
	}
	if err := r.RemoveRule("app"); err != nil {
		t.Fatal(err)
	}
	if r.HasProcessRules() {
		t.Fatal("после удаления последней программы остался поиск процесса")
	}
}

func TestTUNProcessMatcher(t *testing.T) {
	in := &session.Inbound{Name: "tun", Process: &session.Process{Name: "ChatGPT", Path: "C:/Apps/ChatGPT.exe"}}
	ctx := dns.ContextWithDNSClient(&rs.Context{Inbound: in}, nil)
	for _, tc := range []struct {
		rules []string
		want  bool
	}{
		{[]string{"ChatGPT.exe", "C:/Apps/ChatGPT.exe", "C:/Apps/"}, true},
		{[]string{"chatgpt.exe", "CHATGPT.EXE", "c:/APPS/chatgpt.EXE", "c:/apps/"}, runtime.GOOS == "windows"},
		{[]string{"ChatGPT2.exe", "C:/App/", "D:/Apps/ChatGPT.exe"}, false},
	} {
		for _, rule := range tc.rules {
			if got := router.NewProcessNameMatcher([]string{rule}).Apply(ctx); got != tc.want {
				t.Errorf("правило %q, совпадение %v, ожидалось %v", rule, got, tc.want)
			}
		}
	}
}

type closingReader struct {
	net.Conn
	cancel context.CancelFunc
}

func (r closingReader) ReadMultiBuffer() (buf.MultiBuffer, error) {
	r.Close()
	r.cancel() // blackhole для UDP иначе ждёт тайм-аут
	return nil, io.EOF
}

// На первом чтении сокет уже закрывается. Диспетчер должен передать правилу
// владельца, определённого до чтения. Оба исходящих локально отбрасывают трафик.
func TestTUNProcessBeforeSniffing(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("ранний поиск процесса включён в Windows")
	}
	inst, err := core.StartInstance("json", []byte(`{
		"log":{"loglevel":"none"},
		"outbounds":[{"tag":"miss","protocol":"blackhole"},{"tag":"match","protocol":"blackhole"}],
		"routing":{"rules":[{"type":"field","process":["self/"],"outboundTag":"match"}]}
	}`))
	if err != nil {
		t.Fatal(err)
	}
	defer inst.Close()
	dispatcher := inst.GetFeature(routing.DispatcherType()).(routing.Dispatcher)
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	d := net.Dialer{Timeout: 2 * time.Second, LocalAddr: &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)}}
	c, err := d.Dial("tcp4", l.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	peer, err := l.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	if err := c.(*net.TCPConn).SetLinger(0); err != nil {
		t.Fatal(err)
	}
	t.Run("TCP", func(t *testing.T) { checkTUNOwner(t, inst, dispatcher, c) })

	udp, err := net.Dial("udp4", l.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer udp.Close()
	t.Run("UDP", func(t *testing.T) { checkTUNOwner(t, inst, dispatcher, udp) })
}

func checkTUNOwner(t *testing.T, inst *core.Instance, dispatcher routing.Dispatcher, c net.Conn) {
	in := &session.Inbound{Name: "tun", Source: xnet.DestinationFromAddr(c.LocalAddr())}
	out := &session.Outbound{}
	ctx := context.WithValue(t.Context(), core.XrayKey(1), inst)
	ctx = session.ContextWithInbound(ctx, in)
	ctx = session.ContextWithOutbounds(ctx, []*session.Outbound{out})
	ctx = session.ContextWithContent(ctx, &session.Content{SniffingRequest: session.SniffingRequest{Enabled: true}})
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	link := &transport.Link{Reader: closingReader{c, cancel}, Writer: buf.Discard}
	if err := dispatcher.DispatchLink(ctx, xnet.DestinationFromAddr(c.RemoteAddr()), link); err != nil {
		t.Fatal(err)
	}
	if in.Process == nil || in.Process.PID != os.Getpid() || out.Tag != "match" {
		t.Fatalf("потерян владелец короткого соединения, процесс %+v, исходящий %q", in.Process, out.Tag)
	}
}
