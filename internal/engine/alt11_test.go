package engine

import (
	"bytes"
	"crypto/tls"
	"encoding/binary"
	"io"
	"net"
	"os"
	"testing"
	"time"

	xtls "github.com/xtls/xray-core/common/protocol/tls"
)

func flowsealBlob(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile("testdata/flowseal/" + name + ".bin")
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// Настоящий TLS ClientHello в памяти. Запросов к Discord тест не делает.
func discordHello(t *testing.T) []byte {
	t.Helper()
	client, peer := net.Pipe()
	defer client.Close()
	defer peer.Close()
	const domain = "updates.discord.com"
	go tls.Client(client, &tls.Config{ServerName: domain}).Handshake()
	peer.SetReadDeadline(time.Now().Add(2 * time.Second))
	header := make([]byte, 5)
	if _, err := io.ReadFull(peer, header); err != nil {
		t.Fatal(err)
	}
	record := append(header, make([]byte, binary.BigEndian.Uint16(header[3:]))...)
	if _, err := io.ReadFull(peer, record[5:]); err != nil {
		t.Fatal(err)
	}
	if h, err := xtls.SniffTLS(record); err != nil || h.Domain() != domain {
		t.Fatalf("не удалось прочесть ClientHello: %v", err)
	}
	return record
}

// В ALT11 (Domain TLS) оба шаблона занимают тот же диапазон SEQ, что и начало
// настоящего ClientHello. Без меток времени tcp_ts не меняет пакет.
func TestTunALT11DiscordUpdates(t *testing.T) {
	stun := flowsealBlob(t, "stun2")
	sferum := flowsealBlob(t, "tls_clienthello_www_sferum_ru")
	hello := discordHello(t)
	for _, tc := range []struct {
		name     string
		stamps   bool
		fakeOpts []byte
	}{
		{"no_timestamps", false, nil},
		{"old_timestamp", true, stamp(testTS + 2 - 600000)},
		{"missing_timestamp", true, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st, c, ack := openTestTCP(t, 443, tc.stamps, false)
			send := func(seq uint32, data, opts []byte) {
				st.Input(seg{seq: seq, ack: ack, flags: tcpACK | tcpPSH, ttl: 128, options: opts, payload: data}.packet(443))
			}
			for _, data := range [][]byte{stun, sferum} {
				for range 8 {
					send(1001, data, tc.fakeOpts)
				}
			}
			var opts []byte
			if tc.stamps {
				opts = stamp(testTS + 2)
			}
			// multisplit:pos=1:seqovl=661. В этом сегменте после шаблона есть
			// один настоящий байт. Его нельзя отбрасывать вместе с шаблоном.
			send(1001-661, append(bytes.Clone(sferum), hello[0]), opts)
			for offset := 1; offset < len(hello); offset += 1400 {
				send(1001+uint32(offset), hello[offset:min(offset+1400, len(hello))], opts)
			}
			expectPayload(t, c, hello)
		})
	}
}

func TestTunALT11KeepsTCP(t *testing.T) {
	for _, tc := range []struct {
		name                       string
		port                       uint16
		remote, midstream, changed bool
	}{
		{name: "one_byte_changed", port: 443, changed: true},
		{name: "midstream", port: 443, midstream: true},
		{name: "other_port", port: 9443},
		{name: "remote_tun", port: 443, remote: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st, c, ack := openTestTCP(t, tc.port, false, tc.remote)
			data := flowsealBlob(t, "tls_clienthello_www_sferum_ru")
			if tc.changed {
				data[len(data)-1] ^= 1
			}
			seq := uint32(1001)
			if tc.midstream {
				st.Input(seg{seq: seq, ack: ack, flags: tcpACK, ttl: 128, payload: []byte{1}}.packet(tc.port))
				expectPayload(t, c, []byte{1})
				seq++
			}
			st.Input(seg{seq: seq, ack: ack, flags: tcpACK | tcpPSH, ttl: 128, payload: data}.packet(tc.port))
			expectPayload(t, c, data)
		})
	}
}

// IPv4 допускает нулевую контрольную сумму UDP.
func udpPacket(port uint16, payload []byte) []byte {
	pkt := make([]byte, 28+len(payload))
	pkt[0], pkt[8], pkt[9] = 0x45, 128, 17
	binary.BigEndian.PutUint16(pkt[2:], uint16(len(pkt)))
	copy(pkt[12:], cliAddr.AsSlice())
	copy(pkt[16:], srvAddr.AsSlice())
	binary.BigEndian.PutUint16(pkt[10:], fold(sum16(pkt[:20], 0)))
	binary.BigEndian.PutUint16(pkt[20:], 50000)
	binary.BigEndian.PutUint16(pkt[22:], port)
	binary.BigEndian.PutUint16(pkt[24:], uint16(len(pkt)-20))
	copy(pkt[28:], payload)
	return pkt
}

func TestTunALT11QUIC(t *testing.T) {
	for _, name := range []string{"quic_initial_www_google_com", "quic_initial_www_google_com_2", "quic_initial_www_google_com_3"} {
		t.Run(name, func(t *testing.T) {
			data := flowsealBlob(t, name)
			st, _, conns := testStack(t, false)
			st.Input(udpPacket(443, data))
			// Датаграмма с тем же заголовком и длиной, но другим содержимым.
			data[len(data)-1] ^= 1
			st.Input(udpPacket(443, data))
			expectPayload(t, conns.accept(t), data)
		})
	}
}

func TestTunALT11KeepsUDP(t *testing.T) {
	data := flowsealBlob(t, "quic_initial_www_google_com_2")
	for _, tc := range []struct {
		name   string
		port   uint16
		remote bool
	}{
		{"other_port", 9443, false},
		{"remote_tun", 443, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st, _, conns := testStack(t, tc.remote)
			st.Input(udpPacket(tc.port, data))
			expectPayload(t, conns.accept(t), data)
		})
	}
}
