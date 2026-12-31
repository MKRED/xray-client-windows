package profile

import (
	"context"
	"strings"
	"testing"
	"time"

	xnet "github.com/xtls/xray-core/common/net"
	"github.com/xtls/xray-core/common/session"
	"github.com/xtls/xray-core/features/outbound"
	_ "github.com/xtls/xray-core/main/distro/all"
)

const testConfig = `{"log":{"loglevel":"none"},"outbounds":[
 {"protocol":"crossway-profile","tag":"country","settings":{
    "outbounds":[
        {"tag":"first","protocol":"trojan","settings":{"address":"127.0.0.1","port":1010,"password":"test"}},
        {"tag":"edge-1","protocol":"trojan","settings":{"address":"127.0.0.1","port":1011,"password":"test"}},
        {"tag":"edge-2","protocol":"trojan","settings":{"address":"127.0.0.1","port":1012,"password":"test"}}
    ],
    "block":["deny"],
    "balancers":[
        {"tag":"fast","selector":["edge-"],"strategy":{"type":"leastPing"},"fallbackTag":"first"},
        {"tag":"load","selector":["edge-"],"strategy":{"type":"leastLoad","settings":{"expected":1,"tolerance":0.01}},"fallbackTag":"first"},
        {"tag":"rotate","selector":["edge-"],"strategy":{"type":"roundRobin"}}
    ],
    "rules":[
        {"outboundTag":"deny"},
        {"domain":["regexp:["],"network":"tcp","outboundTag":"deny"},
        {"network":[],"port":443,"outboundTag":"deny"},
        {"domain":["ext:file:private"],"network":"tcp","outboundTag":"deny"},
        {"ip":["geoip:private"],"network":"tcp","outboundTag":"deny"},
        {"network":"tcp","outboundTag":"direct"},
        {"network":"tcp","webhook":{"url":"https://invalid.test"},"outboundTag":"deny"},
        {"domain":["full:test.invalid","geosite:example"],"outboundTag":"edge-2"},
        {"ip":["192.0.2.0/24"],"outboundTag":"edge-1"},
        {"network":"udp","port":"443","outboundTag":"deny"},
        {"port":"80,443","balancerTag":"load"},
        {"port":8080,"balancerTag":"fast"},
        {"port":"8100-8105","balancerTag":"rotate"}
    ]
 }}]}`

func TestLocalRouting(t *testing.T) {
	cfg, groups, err := Decode(strings.NewReader(testConfig))
	if err != nil {
		t.Fatal(err)
	}
	inst, err := New(cfg, groups)
	if err != nil {
		t.Fatal(err)
	}
	defer inst.Close()
	if err := inst.Start(); err != nil {
		t.Fatal(err)
	}
	m := inst.GetFeature(outbound.ManagerType()).(outbound.Manager)
	g := m.GetHandler("country").(*group)
	if m.GetDefaultHandler() != g || m.GetHandler("edge-1") != nil {
		t.Fatal("internal node escaped its profile")
	}
	check := func(dest, want string) {
		t.Helper()
		d, err := xnet.ParseDestination(dest)
		if err != nil {
			t.Fatal(err)
		}
		ctx := session.ContextWithOutbounds(context.Background(), []*session.Outbound{{Target: d}})
		got := "blocked"
		if h := g.pick(ctx); h != nil {
			got = h.Tag()
		}
		if got != want {
			t.Errorf("%s routed to %s, want %s", dest, got, want)
		}
	}
	check("tcp:example.org:1000", "first")
	check("tcp:test.invalid:443", "edge-2")
	check("tcp:192.0.2.100:443", "edge-1")
	check("udp:example.org:443", "blocked")
	check("tcp:example.org:8101", "edge-1")
	check("tcp:example.org:8101", "edge-2")
	g.members[1].record(250)
	g.members[2].record(60)
	check("tcp:example.org:8080", "edge-2")
	check("tcp:example.org:443", "edge-2")
	g.members[2].record(-1)
	check("tcp:example.org:443", "edge-1")
	g.members[1].record(-1)
	check("tcp:example.org:443", "first")
	if !g.members[1].status(time.Now().Add(time.Minute)).Alive {
		t.Fatal("failed node should be retried")
	}

	// A second copy can use identical private tags with different health.
	groups[0].Tag = "another"
	if err = Add(inst, &groups[0]); err != nil {
		t.Fatal(err)
	}
	g = m.GetHandler("another").(*group)
	check("tcp:example.org:443", "edge-1")
}

func TestNoRawExits(t *testing.T) {
	for _, p := range []string{"freedom", "loopback", "crossway-profile"} {
		cfg, groups, err := Decode(strings.NewReader(strings.Replace(testConfig, "trojan", p, 1)))
		if err != nil {
			t.Fatal(err)
		}
		if inst, err := New(cfg, groups); err == nil {
			inst.Close()
			t.Errorf("accepted nested %s", p)
		}
	}
}
