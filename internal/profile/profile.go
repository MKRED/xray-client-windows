// Package profile exposes an Xray JSON profile as one outbound. Its private
// router can select only the profile's own proxy nodes or reject a connection.
package profile

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strconv"

	manager "github.com/xtls/xray-core/app/proxyman/outbound"
	"github.com/xtls/xray-core/app/router"
	"github.com/xtls/xray-core/common"
	"github.com/xtls/xray-core/common/serial"
	"github.com/xtls/xray-core/core"
	"github.com/xtls/xray-core/features/outbound"
	routingsession "github.com/xtls/xray-core/features/routing/session"
	"github.com/xtls/xray-core/infra/conf"
	loader "github.com/xtls/xray-core/infra/conf/serial"
	"github.com/xtls/xray-core/transport"
)

const protocol = "crossway-profile"

// Decode separates CrossWay profiles from the normal Xray outbounds.
func Decode(r io.Reader) (*core.Config, []conf.OutboundDetourConfig, error) {
	c, err := loader.DecodeJSONConfig(r)
	if err != nil {
		return nil, nil, err
	}
	var profiles []conf.OutboundDetourConfig
	plain := c.OutboundConfigs[:0]
	for _, o := range c.OutboundConfigs {
		if o.Protocol == protocol {
			profiles = append(profiles, o)
		} else {
			plain = append(plain, o)
		}
	}
	c.OutboundConfigs = plain
	cfg, err := c.Build()
	return cfg, profiles, err
}

// New registers the observer before Start, even for a later hot subscription update.
func New(cfg *core.Config, profiles []conf.OutboundDetourConfig) (*core.Instance, error) {
	inst, err := core.New(cfg)
	if err != nil {
		return nil, err
	}
	if err = inst.AddFeature(observer{}); err != nil {
		inst.Close()
		return nil, err
	}
	for i := range profiles {
		if err := Add(inst, &profiles[i]); err != nil {
			inst.Close()
			return nil, err
		}
	}
	return inst, nil
}

func Add(inst *core.Instance, o *conf.OutboundDetourConfig) error {
	h, err := Build(inst, o)
	if err != nil {
		return err
	}
	m := inst.GetFeature(outbound.ManagerType()).(outbound.Manager)
	if err = m.AddHandler(context.Background(), h); err != nil {
		h.Close()
	}
	return err
}

func Build(inst *core.Instance, o *conf.OutboundDetourConfig) (outbound.Handler, error) {
	var cfg any
	if o.Protocol == protocol {
		cfg = &spec{tag: o.Tag}
		if o.Settings == nil || json.Unmarshal(*o.Settings, cfg) != nil {
			return nil, errors.New("некорректный профиль Xray")
		}
	} else {
		built, err := o.Build()
		if err != nil {
			return nil, err
		}
		cfg = built
	}
	obj, err := core.CreateObject(inst, cfg)
	if err != nil {
		return nil, err
	}
	return obj.(outbound.Handler), nil
}

type spec struct {
	tag       string
	Outbounds []conf.OutboundDetourConfig
	Block     []string
	Rules     []json.RawMessage
	Balancers []json.RawMessage
}

type group struct {
	tag     string
	nodes   *manager.Manager
	router  *router.Router
	members []*member
}

// Use the same context and statistics as ordinary Xray handlers. No nested
// instances, global routing rules or tag namespaces from the subscription.
func init() {
	common.Must(common.RegisterConfig((*spec)(nil), func(ctx context.Context, config any) (any, error) {
		s := config.(*spec)
		m, err := manager.New(ctx, nil)
		if err != nil {
			return nil, err
		}
		g := &group{tag: s.tag, nodes: m, router: new(router.Router)}
		if err := g.configure(ctx, s); err != nil {
			m.Close()
			return nil, errors.New("не удалось собрать профиль Xray")
		}
		return g, nil
	}))
}

func (g *group) configure(ctx context.Context, s *spec) error {
	if len(s.Outbounds) == 0 {
		return errors.New("empty profile")
	}
	for i, o := range s.Outbounds {
		if o.Protocol != "vless" && o.Protocol != "trojan" {
			return errors.New("invalid member")
		}
		tag := o.Tag
		if tag == "" || g.nodes.GetHandler(tag) != nil {
			tag = tag + "#" + strconv.Itoa(i)
			for g.nodes.GetHandler(tag) != nil {
				tag += "#"
			}
		}
		// The local manager sees the provider's tag. The core counts all
		// traffic under the public profile tag, including ping and speed tests.
		o.Tag = g.tag
		h, err := Build(core.MustFromContext(ctx), &o)
		if err != nil {
			return err
		}
		node := &member{Handler: h, tag: tag}
		if err = g.nodes.AddHandler(ctx, node); err != nil {
			h.Close()
			return err
		}
		g.members = append(g.members, node)
	}
	cfg := s.routing(g.nodes)
	ctx = context.WithValue(ctx, profileKey{}, g)
	return g.router.Init(ctx, cfg, nil, g.nodes, nil)
}

func (g *group) Tag() string                        { return g.tag }
func (g *group) Start() error                       { return g.nodes.Start() }
func (g *group) Close() error                       { return errors.Join(g.router.Close(), g.nodes.Close()) }
func (*group) SenderSettings() *serial.TypedMessage { return nil }
func (*group) ProxySettings() *serial.TypedMessage  { return nil }

func (g *group) pick(ctx context.Context) outbound.Handler {
	r, err := g.router.PickRoute(routingsession.AsRoutingContext(ctx))
	if errors.Is(err, common.ErrNoClue) {
		return g.nodes.GetDefaultHandler()
	}
	if err != nil {
		return nil
	}
	return g.nodes.GetHandler(r.GetOutboundTag())
}

func (g *group) Dispatch(ctx context.Context, link *transport.Link) {
	if target := g.pick(ctx); target != nil {
		target.Dispatch(ctx, link)
		return
	}
	// An explicit blackhole or a failed selection must never escape the group.
	common.Interrupt(link.Writer)
	common.Interrupt(link.Reader)
}
