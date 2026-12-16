package engine

import "github.com/xtls/xray-core/proxy/tun"

// Сборка со старым vendor/ не должна молча пропускать фильтры TUN.
// Обе правки Xray-core из patches/xray-core накладывает scripts/patch-xray.sh.
const _ = tun.FakeFilter
const _ = tun.ALT11Filter
