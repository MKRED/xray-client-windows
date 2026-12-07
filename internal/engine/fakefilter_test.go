package engine

import (
	"context"
	"encoding/binary"
	"io"
	"net/netip"
	"testing"
	"time"

	xnet "github.com/xtls/xray-core/common/net"
	"github.com/xtls/xray-core/proxy/tun"
)

// Обманки zapret идут в TUN прямо перед настоящим ClientHello, с тем же номером последовательности.
// Стек Xray не должен принимать их за данные: иначе в соединение уходит мусор, а настоящий пакет
// отбрасывается как повтор (YouTube не открывается).

type fakeTun struct{ out chan []byte }

func (t *fakeTun) Start() error                        { return nil }
func (t *fakeTun) Close() error                        { return nil }
func (t *fakeTun) Name() (string, error)               { return "test", nil }
func (t *fakeTun) Index() (int, error)                 { return 1, nil }
func (t *fakeTun) ReadPacket(b []byte) ([]byte, error) { select {} }
func (t *fakeTun) WritePacket(header, payload []byte) error {
	t.out <- append(append([]byte(nil), header...), payload...)
	return nil
}

// connCatcher отдаёт в канал соединения, которые принял стек
type connCatcher chan io.Reader

func (c connCatcher) HandleConnection(conn xnet.Conn, _ xnet.Destination) {
	c <- conn
}

var (
	cliAddr = netip.MustParseAddr("10.0.0.2")
	srvAddr = netip.MustParseAddr("1.2.3.4")
)

const (
	tcpFIN = 1 << iota
	tcpSYN
	tcpRST
	tcpPSH
	tcpACK
)

type seg struct {
	seq, ack uint32
	flags    byte
	ttl      byte
	options  []byte
	payload  []byte
	badsum   bool
	// ackDelta сдвигает подтверждение обманки
	ackDelta int32
	// stamps: соединение с метками времени TCP (Windows с timestamps=enabled), tsDelta сдвигает метку обманки
	stamps  bool
	tsDelta int32
}

// hasStamp: есть ли среди опций TCP метка времени
func hasStamp(o []byte) bool {
	for len(o) > 0 {
		switch {
		case o[0] == 0:
			return false
		case o[0] == 1:
			o = o[1:]
		case len(o) < 2 || int(o[1]) < 2 || int(o[1]) > len(o):
			return false
		case o[0] == 8:
			return true
		default:
			o = o[o[1]:]
		}
	}
	return false
}

// stamp — опция метки времени TCP (с выравниванием)
func stamp(v uint32) []byte {
	o := []byte{1, 1, 8, 10, 0, 0, 0, 0, 0, 0, 0, 0}
	binary.BigEndian.PutUint32(o[4:], v)
	return o
}

func sum16(b []byte, s uint32) uint32 {
	for len(b) > 1 {
		s += uint32(b[0])<<8 | uint32(b[1])
		b = b[2:]
	}
	if len(b) == 1 {
		s += uint32(b[0]) << 8
	}
	return s
}

func fold(s uint32) uint16 {
	for s>>16 != 0 {
		s = s&0xffff + s>>16
	}
	return ^uint16(s)
}

// packet собирает IPv4-пакет TCP от клиента к серверу
func (s seg) packet() []byte {
	tcpLen := 20 + len(s.options)
	b := make([]byte, 20+tcpLen+len(s.payload))
	b[0] = 0x45
	binary.BigEndian.PutUint16(b[2:], uint16(len(b)))
	b[8] = s.ttl
	b[9] = 6
	src, dst := cliAddr.As4(), srvAddr.As4()
	copy(b[12:], src[:])
	copy(b[16:], dst[:])
	binary.BigEndian.PutUint16(b[10:], fold(sum16(b[:20], 0)))
	t := b[20:]
	binary.BigEndian.PutUint16(t[0:], 50000)
	binary.BigEndian.PutUint16(t[2:], 443)
	binary.BigEndian.PutUint32(t[4:], s.seq)
	binary.BigEndian.PutUint32(t[8:], s.ack)
	t[12] = byte(tcpLen/4) << 4
	t[13] = s.flags
	binary.BigEndian.PutUint16(t[14:], 65535)
	copy(t[20:], s.options)
	copy(t[tcpLen:], s.payload)
	pseudo := sum16(src[:], 0)
	pseudo = sum16(dst[:], pseudo)
	pseudo += 6 + uint32(len(t))
	c := fold(sum16(t, pseudo))
	if s.badsum {
		c ^= 0x5555
	}
	binary.BigEndian.PutUint16(t[16:], c)
	return b
}

func TestTunDropsZapretFakes(t *testing.T) {
	md5 := append([]byte{19, 18}, make([]byte, 16)...)
	md5 = append(md5, 1, 1) // выравнивание до 4 байт
	real := []byte("\x16\x03\x01REAL-CLIENT-HELLO")
	fakeData := []byte("\x16\x03\x01FAKE-CLIENT-HELLO")
	cases := []struct {
		name string
		fake seg
	}{
		{"badsum", seg{ttl: 128, badsum: true}},
		{"ttl", seg{ttl: 4}},
		{"md5sig", seg{ttl: 128, options: md5}},
		// tcp_ack: верный seq, подтверждение сдвинуто (по умолчанию в zapret на -66000) или дальше отправленного
		{"tcp_ack_back", seg{ttl: 128, ackDelta: -66000}},
		{"tcp_ack_ahead", seg{ttl: 128, ackDelta: 100000}},
		// tcp_ts: метка времени на 10 минут старше (PAWS), так у Flowseal в большинстве стратегий
		{"tcp_ts", seg{ttl: 128, stamps: true, tsDelta: -600000}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			tn := &fakeTun{out: make(chan []byte, 64)}
			conns := make(connCatcher, 1)
			st, err := tun.NewStack(ctx, tun.StackOptions{Tun: tn, MTU: 1500, IdleTimeout: time.Minute}, conns)
			if err != nil {
				t.Fatal(err)
			}
			defer st.Close()

			const ts = 1000000
			var synOpts, ackOpts, realOpts []byte
			if tc.fake.stamps {
				synOpts, ackOpts, realOpts = stamp(ts), stamp(ts+1), stamp(ts+2)
			}
			st.Input(seg{seq: 1000, flags: tcpSYN, ttl: 128, options: synOpts}.packet())
			var synAck []byte
			select {
			case synAck = <-tn.out:
			case <-time.After(2 * time.Second):
				t.Fatal("нет SYN-ACK")
			}
			if synAck[20+13]&(tcpSYN|tcpACK) != tcpSYN|tcpACK {
				t.Fatalf("ждали SYN-ACK, флаги %#x", synAck[33])
			}
			if tc.fake.stamps && !hasStamp(synAck[40:20+int(synAck[32]>>4)*4]) {
				t.Fatal("SYN-ACK без меток времени: TUN их не принял")
			}
			iss := binary.BigEndian.Uint32(synAck[20+4:])
			st.Input(seg{seq: 1001, ack: iss + 1, flags: tcpACK, ttl: 128, options: ackOpts}.packet())
			var c io.Reader
			select {
			case c = <-conns:
			case <-time.After(2 * time.Second):
				t.Fatal("соединение не принято")
			}

			f := tc.fake
			f.seq, f.ack, f.flags, f.payload = 1001, iss+1+uint32(f.ackDelta), tcpACK|tcpPSH, fakeData
			if f.stamps {
				f.options = stamp(uint32(ts + 2 + f.tsDelta))
			}
			st.Input(f.packet())
			st.Input(seg{seq: 1001, ack: iss + 1, flags: tcpACK | tcpPSH, ttl: 128, options: realOpts, payload: real}.packet())

			got := make([]byte, len(real))
			done := make(chan error, 1)
			go func() { _, err := io.ReadFull(c, got); done <- err }()
			select {
			case err := <-done:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("данные не пришли")
			}
			if string(got) != string(real) {
				t.Fatalf("в соединение попала обманка: %q", got)
			}
		})
	}
}
