// Package netstate reads local TCP state without a UI or command-output parser.
package netstate

import (
	"context"
	"fmt"
	"net/netip"
	"sort"
	"time"
)

type State uint32

const Listening State = 2
const Established State = 5

func (s State) String() string {
	switch s {
	case 1:
		return "CLOSED"
	case 2:
		return "LISTENING"
	case 3:
		return "SYN-SENT"
	case 4:
		return "SYN-RECEIVED"
	case 5:
		return "ESTABLISHED"
	case 6:
		return "FIN-WAIT-1"
	case 7:
		return "FIN-WAIT-2"
	case 8:
		return "CLOSE-WAIT"
	case 9:
		return "CLOSING"
	case 10:
		return "LAST-ACK"
	case 11:
		return "TIME-WAIT"
	case 12:
		return "DELETE-TCB"
	default:
		return "UNKNOWN"
	}
}

type Row struct {
	Local, Remote    netip.AddrPort
	State            State
	PID              uint32
	Name, NameStatus string
	Created          uint64
}

func (r Row) Key() string {
	return fmt.Sprintf("%s/%s/%d/%d/%d", r.Local, r.Remote, r.State, r.PID, r.Created)
}
func (r Row) Process() string {
	if r.Name != "" {
		return r.Name
	}
	if r.NameStatus != "" {
		return r.NameStatus
	}
	return "未知"
}

type Snapshot struct {
	Rows    []Row
	At      time.Time
	Warning string
}
type Source interface {
	Read(context.Context) (Snapshot, error)
}

func Listeners(s Snapshot) []Row {
	var out []Row
	for _, r := range s.Rows {
		if r.State == Listening {
			out = append(out, r)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if c := a.Local.Addr().Compare(b.Local.Addr()); c != 0 {
			return c < 0
		}
		if a.Local.Port() != b.Local.Port() {
			return a.Local.Port() < b.Local.Port()
		}
		return a.PID < b.PID
	})
	return out
}

// Connections filters local rows. Wildcards match only their own address family.
// listenerPID==0 means an explicit endpoint filter, without owner attribution.
func Connections(s Snapshot, target netip.AddrPort, listenerPID uint32, loopback, allStates bool) []Row {
	var out []Row
	for _, r := range s.Rows {
		if r.State == Listening || (!allStates && r.State != Established) || r.Local.Port() != target.Port() {
			continue
		}
		if r.Local.Addr().Is4() != target.Addr().Is4() {
			continue
		}
		if !target.Addr().IsUnspecified() && r.Local.Addr() != target.Addr() {
			continue
		}
		if listenerPID != 0 && r.PID != listenerPID {
			continue
		}
		if !loopback && r.Local.Addr().IsLoopback() && r.Remote.Addr().IsLoopback() {
			continue
		}
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if c := a.Remote.Compare(b.Remote); c != 0 {
			return c < 0
		}
		return a.PID < b.PID
	})
	return out
}

// LocalPeer reports only a unique reversed tuple from this local snapshot.
func LocalPeer(s Snapshot, r Row) (Row, bool) {
	var peer Row
	count := 0
	for _, v := range s.Rows {
		if v.State == Established && v.Local == r.Remote && v.Remote == r.Local {
			peer = v
			count++
		}
	}
	return peer, count == 1
}
