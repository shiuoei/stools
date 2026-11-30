package netstate

import (
	"net/netip"
	"testing"
)

func TestOwnerAndEndpointMatching(t *testing.T) {
	server := Row{Local: netip.MustParseAddrPort("127.0.0.1:8080"), Remote: netip.MustParseAddrPort("127.0.0.1:43000"), State: Established, PID: 12}
	client := Row{Local: server.Remote, Remote: server.Local, State: Established, PID: 34}
	s := Snapshot{Rows: []Row{server, client, {Local: netip.MustParseAddrPort("[::1]:8080"), State: Established, PID: 56}}}
	if got := Connections(s, netip.MustParseAddrPort("0.0.0.0:8080"), 0, true, false); len(got) != 1 || got[0].PID != 12 {
		t.Fatal("wildcard family or local owner wrong")
	}
	if got := Connections(s, netip.MustParseAddrPort("0.0.0.0:8080"), 0, false, false); len(got) != 0 {
		t.Fatal("loopback filtering failed")
	}
	peer, ok := LocalPeer(s, server)
	if !ok || peer.PID != 34 {
		t.Fatal("local reverse tuple was not used")
	}
	s.Rows = append(s.Rows, client)
	if _, ok := LocalPeer(s, server); ok {
		t.Fatal("ambiguous peer was guessed")
	}
}
