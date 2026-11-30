package netstate

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"net/netip"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var tcpTableProc = windows.NewLazySystemDLL("iphlpapi.dll").NewProc("GetExtendedTcpTable")

type processInfo struct {
	name, status string
	created      uint64
	expires      time.Time
}
type Reader struct {
	mu    sync.Mutex
	cache map[uint32]processInfo
}

func Supported() bool { return true }

func readTable(family uint32) ([]Row, error) {
	if err := tcpTableProc.Find(); err != nil {
		return nil, errors.New("系统 TCP 查询接口不可用")
	}
	var size uint32
	ret, _, _ := tcpTableProc.Call(0, uintptr(unsafe.Pointer(&size)), 0, uintptr(family), 5, 0) // TCP_TABLE_OWNER_PID_ALL
	if ret != uintptr(windows.ERROR_INSUFFICIENT_BUFFER) && ret != 0 {
		return nil, fmt.Errorf("TCP 表查询失败（%d）", ret)
	}
	for retry := 0; retry < 4; retry++ {
		if size < 4 || size > 64<<20 {
			return nil, errors.New("系统 TCP 表大小异常")
		}
		buf := make([]byte, int(size))
		capacity := size
		ret, _, _ = tcpTableProc.Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)), 0, uintptr(family), 5, 0)
		if ret == uintptr(windows.ERROR_INSUFFICIENT_BUFFER) {
			continue
		}
		if ret != 0 {
			return nil, fmt.Errorf("TCP 表读取失败（%d）", ret)
		}
		if size > capacity {
			return nil, errors.New("系统 TCP 表超出缓冲区")
		}
		return parseTable(buf[:size], family)
	}
	return nil, errors.New("TCP 表变化过快，请重新刷新")
}

func parseTable(buf []byte, family uint32) ([]Row, error) {
	rowSize := 24
	if family == windows.AF_INET6 {
		rowSize = 56
	} else if family != windows.AF_INET {
		return nil, errors.New("不支持的地址族")
	}
	if len(buf) < 4 {
		return nil, errors.New("TCP 表数据不完整")
	}
	n := uint64(binary.LittleEndian.Uint32(buf))
	if n > uint64((len(buf)-4)/rowSize) {
		return nil, errors.New("TCP 表行数异常")
	}
	rows := make([]Row, 0, int(n))
	port := func(b []byte) uint16 { return binary.BigEndian.Uint16(b[:2]) }
	for i := 0; i < int(n); i++ {
		b := buf[4+i*rowSize : 4+(i+1)*rowSize]
		var row Row
		if family == windows.AF_INET {
			row.State = State(binary.LittleEndian.Uint32(b))
			row.PID = binary.LittleEndian.Uint32(b[20:])
			row.Local = netip.AddrPortFrom(netip.AddrFrom4([4]byte(b[4:8])), port(b[8:12]))
			row.Remote = netip.AddrPortFrom(netip.AddrFrom4([4]byte(b[12:16])), port(b[16:20]))
		} else {
			local, remote := netip.AddrFrom16([16]byte(b[:16])), netip.AddrFrom16([16]byte(b[24:40]))
			if scope := binary.LittleEndian.Uint32(b[16:20]); scope != 0 {
				local = local.WithZone(strconv.FormatUint(uint64(scope), 10))
			}
			if scope := binary.LittleEndian.Uint32(b[40:44]); scope != 0 {
				remote = remote.WithZone(strconv.FormatUint(uint64(scope), 10))
			}
			row.Local = netip.AddrPortFrom(local, port(b[20:24]))
			row.Remote = netip.AddrPortFrom(remote, port(b[44:48]))
			row.State = State(binary.LittleEndian.Uint32(b[48:52]))
			row.PID = binary.LittleEndian.Uint32(b[52:56])
		}
		rows = append(rows, row)
	}
	return rows, nil
}

func (r *Reader) process(pid uint32, now time.Time) processInfo {
	if pid == 0 {
		return processInfo{status: "系统 / 无拥有者"}
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			return processInfo{status: "权限不足"}
		}
		return processInfo{status: "进程已退出或不可查询"}
	}
	defer windows.CloseHandle(h)
	var created, exit, kernel, user windows.Filetime
	var identity uint64
	if windows.GetProcessTimes(h, &created, &exit, &kernel, &user) == nil {
		identity = uint64(created.HighDateTime)<<32 | uint64(created.LowDateTime)
	}
	if p, ok := r.cache[pid]; ok && identity != 0 && p.created == identity && now.Before(p.expires) {
		return p
	}
	buf := make([]uint16, 32768)
	size := uint32(len(buf))
	if err := windows.QueryFullProcessImageName(h, 0, &buf[0], &size); err != nil {
		return processInfo{status: "名称不可查询", created: identity}
	}
	p := processInfo{name: filepath.Base(windows.UTF16ToString(buf[:size])), created: identity, expires: now.Add(5 * time.Second)}
	if len(r.cache) >= 1024 {
		clear(r.cache)
	}
	r.cache[pid] = p
	return p
}

func (r *Reader) Read(ctx context.Context) (Snapshot, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return Snapshot{}, err
	}
	if r.cache == nil {
		r.cache = make(map[uint32]processInfo)
	}
	s := Snapshot{At: time.Now()}
	var failures []string
	success := 0
	for _, af := range []uint32{windows.AF_INET, windows.AF_INET6} {
		if err := ctx.Err(); err != nil {
			return Snapshot{}, err
		}
		rows, err := readTable(af)
		if err != nil {
			label := "IPv4"
			if af == windows.AF_INET6 {
				label = "IPv6"
			}
			failures = append(failures, label+"："+err.Error())
			continue
		}
		success++
		s.Rows = append(s.Rows, rows...)
	}
	if success == 0 {
		return Snapshot{}, errors.New(strings.Join(failures, "；"))
	}
	infos := make(map[uint32]processInfo)
	for i := range s.Rows {
		if err := ctx.Err(); err != nil {
			return Snapshot{}, err
		}
		pid := s.Rows[i].PID
		p, ok := infos[pid]
		if !ok {
			p = r.process(pid, s.At)
			infos[pid] = p
		}
		s.Rows[i].Name, s.Rows[i].NameStatus, s.Rows[i].Created = p.name, p.status, p.created
	}
	s.Warning = strings.Join(failures, "；")
	return s, nil
}
