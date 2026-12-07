package engine

import "github.com/xtls/xray-core/proxy/tun"

// TUN Xray должен отбрасывать обманки DPI-обходов (zapret/winws): пакеты TCP с малым TTL, опцией MD5 или
// неверной контрольной суммой. В чистом Xray-core этого нет, правка лежит в patches/xray-core и накладывается
// scripts/patch-xray.sh. Ссылка ниже не даёт собрать клиент без неё.
const _ = tun.FakeFilter
