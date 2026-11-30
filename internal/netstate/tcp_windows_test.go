package netstate

import (
	"context"
	"encoding/binary"
	"golang.org/x/sys/windows"
	"net"
	"net/netip"
	"os"
	"testing"
)

func TestBinaryTables(t *testing.T) {
	b := make([]byte, 28)
	binary.LittleEndian.PutUint32(b, 1)
	binary.LittleEndian.PutUint32(b[4:], uint32(Listening))
	copy(b[8:], []byte{127, 0, 0, 1})
	binary.BigEndian.PutUint16(b[12:], 8080)
	binary.LittleEndian.PutUint32(b[24:], 123)
	rows, err := parseTable(b, windows.AF_INET)
	if err != nil || len(rows) != 1 || rows[0].Local.String() != "127.0.0.1:8080" || rows[0].PID != 123 {
		t.Fatalf("IPv4 decode: %v %v", rows, err)
	}
	if _, err := parseTable(b[:27], windows.AF_INET); err == nil {
		t.Fatal("accepted truncated table")
	}
	b = make([]byte, 60)
	binary.LittleEndian.PutUint32(b, 1)
	b[4] = 0xfe
	b[5] = 0x80
	b[19] = 1
	binary.LittleEndian.PutUint32(b[20:], 7)
	binary.BigEndian.PutUint16(b[24:], 443)
	binary.LittleEndian.PutUint32(b[52:], uint32(Listening))
	binary.LittleEndian.PutUint32(b[56:], 456)
	rows, err = parseTable(b, windows.AF_INET6)
	if err != nil || rows[0].Local.String() != "[fe80::1%7]:443" || rows[0].PID != 456 {
		t.Fatalf("IPv6 decode: %v %v", rows, err)
	}
}
func TestNativeLocalTCP(t *testing.T) {
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	c, err := net.Dial("tcp4", l.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	server, err := l.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	s, err := (&Reader{}).Read(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	target := netip.MustParseAddrPort(l.Addr().String())
	found := false
	for _, row := range Listeners(s) {
		if row.Local == target && row.PID == uint32(os.Getpid()) {
			found = true
			if row.Name == "" {
				t.Fatalf("own process name missing: %s", row.NameStatus)
			}
		}
	}
	if !found {
		t.Fatal("native listener/owner not found")
	}
	connections := Connections(s, target, 0, true, false)
	if len(connections) != 1 || connections[0].PID != uint32(os.Getpid()) {
		t.Fatalf("native established row: %v", connections)
	}
	if _, ok := LocalPeer(s, connections[0]); !ok {
		t.Fatal("native loopback peer missing")
	}
}
