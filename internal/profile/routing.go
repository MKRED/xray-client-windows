package profile

import (
	"encoding/json"
	"net/netip"
	"regexp"
	"slices"
	"strings"

	"github.com/xtls/xray-core/app/router"
	"github.com/xtls/xray-core/features/outbound"
	"github.com/xtls/xray-core/infra/conf"
)

// Only local targets are eligible. No provider DNS, direct exits, scripts,
// webhooks, process rules or external GeoData files are installed.
func (s *spec) routing(nodes outbound.Manager) *router.Config {
	cfg := new(router.Config)
	pools := map[string]bool{}
	local := func(tag string) bool {
		return tag != "" && (nodes.GetHandler(tag) != nil || slices.Contains(s.Block, tag))
	}
	for _, raw := range s.Balancers {
		var b conf.BalancingRule
		if json.Unmarshal(raw, &b) != nil || pools[b.Tag] {
			continue
		}
		if !local(b.FallbackTag) {
			b.FallbackTag = ""
		}
		// Restrict strategy settings to scalar thresholds and baselines.
		if b.Strategy.Settings != nil {
			var settings map[string]json.RawMessage
			if json.Unmarshal(*b.Strategy.Settings, &settings) != nil {
				continue
			}
			for key := range settings {
				switch key {
				case "expected", "baselines", "maxRTT", "tolerance":
				default:
					delete(settings, key)
				}
			}
			clean, _ := json.Marshal(settings)
			b.Strategy.Settings = (*json.RawMessage)(&clean)
		}
		built, err := b.Build()
		if err != nil {
			continue
		}
		pools[b.Tag] = true
		cfg.BalancingRule = append(cfg.BalancingRule, built)
	}
	for _, raw := range s.Rules {
		rule := fieldRule(raw)
		if rule == nil {
			continue
		}
		if tag := rule.GetTag(); tag != "" {
			if !local(tag) {
				continue
			}
		} else if !pools[rule.GetBalancingTag()] {
			continue
		}
		cfg.Rule = append(cfg.Rule, rule)
	}
	return cfg
}

// Never drop an unsupported condition from an AND rule, which would make it
// match unrelated destinations. A list within one condition is an OR.
func fieldRule(raw json.RawMessage) *router.RoutingRule {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return nil
	}
	hasCondition := false
	for k, v := range fields {
		if string(v) == "null" {
			return nil
		}
		switch k {
		case "type", "ruleTag":
			delete(fields, k)
		case "outboundTag", "balancerTag":
		case "network", "protocol":
			var list conf.StringList
			if json.Unmarshal(v, &list) != nil || len(list) == 0 || slices.Contains(list, "") {
				return nil
			}
			hasCondition = true
		case "port", "sourcePort":
			hasCondition = true
			var ports string
			if json.Unmarshal(v, &ports) == nil && (ports == "" || strings.Trim(ports, "0123456789, -") != "") {
				return nil
			}
		case "domain", "domains", "ip", "sourceIP":
			hasCondition = true
			var list conf.StringList
			if json.Unmarshal(v, &list) != nil {
				return nil
			}
			valid := list[:0]
			for _, value := range list {
				ok := false
				if k == "domain" || k == "domains" {
					prefix, pattern, found := strings.Cut(value, ":")
					ok = value != "" && !found || pattern != "" && (prefix == "domain" || prefix == "full" || prefix == "keyword")
					if prefix == "regexp" && pattern != "" {
						_, err := regexp.Compile(pattern)
						ok = err == nil
					}
				} else {
					_, addrErr := netip.ParseAddr(value)
					_, prefixErr := netip.ParsePrefix(value)
					ok = addrErr == nil || prefixErr == nil
				}
				if ok {
					valid = append(valid, value)
				}
			}
			if len(valid) == 0 {
				return nil
			}
			fields[k], _ = json.Marshal(valid)
		default:
			return nil
		}
	}
	if !hasCondition {
		return nil
	}
	filtered, _ := json.Marshal(fields)
	c := conf.RouterConfig{RuleList: []json.RawMessage{filtered}}
	built, err := c.Build()
	if err != nil || len(built.Rule) != 1 {
		return nil
	}
	return built.Rule[0]
}
