// Package portscan implements bounded TCP detection without a desktop dependency.
package portscan

import (
	"errors"
	"fmt"
	"net/netip"
	"sort"
	"strconv"
	"strings"
	"time"
)

const MaxHosts = 4096
const MaxProbes = 1_000_000

type Options struct {
	Target, Ports     string
	Start, End        int // optional /24 host suffix restriction; zero means unrestricted
	Timeout           time.Duration
	Concurrency, Rate int
}

type Plan struct {
	options Options
	first   uint32
	hosts   int
	ports   []uint16
}

func DefaultOptions() Options {
	return Options{Ports: "22,80,443", Timeout: 600 * time.Millisecond, Concurrency: 32, Rate: 200}
}
func (p *Plan) Options() Options { return p.options }
func (p *Plan) Hosts() int       { return p.hosts }
func (p *Plan) Ports() int       { return len(p.ports) }
func (p *Plan) Count() int       { return p.hosts * len(p.ports) }
func (p *Plan) Endpoint(i int) netip.AddrPort {
	if i < 0 || i >= p.Count() {
		return netip.AddrPort{}
	}
	n := p.first + uint32(i/len(p.ports))
	return netip.AddrPortFrom(netip.AddrFrom4([4]byte{byte(n >> 24), byte(n >> 16), byte(n >> 8), byte(n)}), p.ports[i%len(p.ports)])
}

func decimal(s string, min, max int) (int, error) {
	if s == "" {
		return 0, errors.New("需要整数")
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return 0, errors.New("需要十进制整数")
		}
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < min || n > max {
		return 0, fmt.Errorf("应为 %d–%d 的整数", min, max)
	}
	return n, nil
}

func ParsePorts(s string) ([]uint16, error) {
	if len(s) > 64<<10 {
		return nil, errors.New("端口表达式过长")
	}
	seen := make([]bool, 65536)
	var ports []uint16
	for _, item := range strings.Split(s, ",") {
		parts := strings.Split(strings.TrimSpace(item), "-")
		if len(parts) > 2 {
			return nil, errors.New("端口格式应为 22,80,443,8000-8100")
		}
		a, err := decimal(strings.TrimSpace(parts[0]), 1, 65535)
		if err != nil {
			return nil, fmt.Errorf("端口：%w", err)
		}
		b := a
		if len(parts) == 2 {
			b, err = decimal(strings.TrimSpace(parts[1]), 1, 65535)
			if err != nil {
				return nil, fmt.Errorf("端口：%w", err)
			}
		}
		if a > b {
			return nil, errors.New("端口区间的起点不能大于终点")
		}
		for n := a; n <= b; n++ {
			if !seen[n] {
				seen[n] = true
				ports = append(ports, uint16(n))
			}
		}
	}
	sort.Slice(ports, func(i, j int) bool { return ports[i] < ports[j] })
	return ports, nil
}

func Build(o Options) (*Plan, error) {
	if o.Timeout < 50*time.Millisecond || o.Timeout > 10*time.Second {
		return nil, errors.New("超时应为 50–10000 ms")
	}
	if o.Concurrency < 1 || o.Concurrency > 254 {
		return nil, errors.New("并发应为 1–254")
	}
	if o.Rate < 1 || o.Rate > 1000 {
		return nil, errors.New("速率应为 1–1000 次/秒")
	}
	ports, err := ParsePorts(o.Ports)
	if err != nil {
		return nil, err
	}
	target := strings.TrimSpace(o.Target)
	if len(target) > 100 {
		return nil, errors.New("目标地址过长")
	}
	if strings.Count(target, ".") == 2 && !strings.Contains(target, "/") {
		target += ".0/24"
	}
	var first netip.Addr
	var count uint64 = 1
	if strings.Contains(target, "/") {
		prefix, e := netip.ParsePrefix(target)
		if e != nil || !prefix.Addr().Is4() {
			return nil, errors.New("请输入有效 IPv4 网段，例如 192.168.1.0/24")
		}
		prefix = prefix.Masked()
		first = prefix.Addr()
		count = uint64(1) << uint(32-prefix.Bits())
		if count > 2 {
			first = first.Next()
			count -= 2
		}
		if o.Start != 0 || o.End != 0 {
			if prefix.Bits() != 24 || o.Start < 1 || o.End > 254 || o.Start > o.End {
				return nil, errors.New("主机尾号范围仅用于 /24，且应满足 1 ≤ 起点 ≤ 终点 ≤ 254")
			}
			b := prefix.Addr().As4()
			b[3] = byte(o.Start)
			first = netip.AddrFrom4(b)
			count = uint64(o.End - o.Start + 1)
		}
		o.Target = prefix.String()
	} else {
		first, err = netip.ParseAddr(target)
		if err != nil || !first.Is4() {
			return nil, errors.New("请输入有效 IPv4 地址，例如 192.168.1.10")
		}
		if o.Start != 0 || o.End != 0 {
			return nil, errors.New("单主机不支持尾号范围")
		}
		o.Target = first.String()
	}
	if count > MaxHosts {
		return nil, fmt.Errorf("目标超过 %d 台，请缩小网段或指定主机范围", MaxHosts)
	}
	if count*uint64(len(ports)) > MaxProbes {
		return nil, fmt.Errorf("单次最多 %d 个端点，请缩小网段或端口范围", MaxProbes)
	}
	b := first.As4()
	n := uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3])
	for i := uint64(0); i < count; i++ {
		v := n + uint32(i)
		a := netip.AddrFrom4([4]byte{byte(v >> 24), byte(v >> 16), byte(v >> 8), byte(v)})
		if a.IsUnspecified() || a.IsMulticast() || v == 0xffffffff {
			return nil, errors.New("目标包含未指定、多播或全局广播地址")
		}
	}
	return &Plan{options: o, first: n, hosts: int(count), ports: ports}, nil
}
