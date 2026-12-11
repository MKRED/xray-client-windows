package engine

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"net"
	"strconv"
	"testing"
	"time"

	"github.com/xtls/xray-core/core"
)

// QUIC Initial с именем www.google.com (тестовый пакет из common/protocol/quic Xray-core)
const quicInitialHex = "cd0000000108f1fb7bcc78aa5e7203a8f86400421531fe825b19541876db6c55c38890cd73149d267a084afee6087304095417a3033df6a81bbb71d8512e7a3e16df1e277cae5df3182cb214b8fe982ba3fdffbaa9ffec474547d55945f0fddbeadfb0b5243890b2fa3da45169e2bd34ec04b2e29382f48d612b28432a559757504d158e9e505407a77dd34f4b60b8d3b555ee85aacd6648686802f4de25e7216b19e54c5f78e8a5963380c742d861306db4c16e4f7fc94957aa50b9578a0b61f1e406b2ad5f0cd3cd271c4d99476409797b0c3cb3efec256118912d4b7e4fd79d9cb9016b6e5eaa4f5e57b637b217755daf8968a4092bed0ed5413f5d04904b3a61e4064f9211b2629e5b52a89c7b19f37a713e41e27743ea6dfa736dfa1bb0a4b2bc8c8dc632c6ce963493a20c550e6fdb2475213665e9a85cfc394da9cec0cf41f0c8abed3fc83be5245b2b5aa5e825d29349f721d30774ef5bf965b540f3d8d98febe20956b1fc8fa047e10e7d2f921c9c6622389e02322e80621a1cf5264e245b7276966eb02932584e3f7038bd36aa908766ad3fb98344025dec18670d6db43a1c5daac00937fce7b7c7d61ff4e6efd01a2bdee0ee183108b926393df4f3d74bbcbb015f240e7e346b7d01c41111a401225ce3b095ab4623a5836169bf9599eeca79d1d2e9b2202b5960a09211e978058d6fc0484eff3e91ce4649a5e3ba15b906d334cf66e28d9ff575406e1ae1ac2febafd72870b6f5d58fc5fb949cb1f40feb7c1d9ce5e71b"

// zapret ставит перед голосом Discord (UDP 50000-50100) поддельный QUIC Initial с чужим именем
// (steamcommunity.com). Ядро по нему узнаёт «домен», и без правки patches/xray-core/0003 отправляет
// весь поток на адрес этого сайта. Имя QUIC должно идти только в маршрутизацию, адрес — оставаться.
func TestQuicSniffKeepsAddress(t *testing.T) {
	pkt, err := hex.DecodeString(quicInitialHex)
	if err != nil {
		t.Fatal(err)
	}
	dst, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer dst.Close()
	free, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	port := free.LocalAddr().(*net.UDPAddr).Port
	free.Close()

	type M = map[string]any
	raw, _ := json.Marshal(M{
		"log": M{"loglevel": "none"},
		"inbounds": []M{{
			"tag": "in", "listen": "127.0.0.1", "port": port, "protocol": "dokodemo-door",
			"settings": M{"address": "127.0.0.1", "port": dst.LocalAddr().(*net.UDPAddr).Port, "network": "udp"},
			"sniffing": M{"enabled": true, "destOverride": []string{"quic"}},
		}},
		"outbounds": []M{{"tag": "direct", "protocol": "freedom"}},
	})
	cfg, err := core.LoadConfig("json", bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	inst, err := core.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := inst.Start(); err != nil {
		t.Fatal(err)
	}
	defer inst.Close()

	c, err := net.Dial("udp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if _, err := c.Write(pkt); err != nil {
		t.Fatal(err)
	}
	dst.SetReadDeadline(time.Now().Add(3 * time.Second))
	got := make([]byte, 2048)
	n, _, err := dst.ReadFromUDP(got)
	if err != nil {
		t.Fatalf("пакет не дошёл до своего адреса (ушёл по имени из QUIC): %v", err)
	}
	if !bytes.Equal(got[:n], pkt) {
		t.Fatal("дошёл не тот пакет")
	}
}
