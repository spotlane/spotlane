package ghcache

import (
	"errors"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const peerRefresh = 2 * time.Second

func PrimaryAddr() (netip.Addr, error) {
	c, err := net.Dial("udp4", "192.0.2.1:9")
	if err != nil {
		return netip.Addr{}, err
	}
	defer func() { _ = c.Close() }()
	ap, err := netip.ParseAddrPort(c.LocalAddr().String())
	if err != nil {
		return netip.Addr{}, err
	}
	a := ap.Addr().Unmap()
	if a.IsLoopback() || a.IsUnspecified() {
		return netip.Addr{}, errors.New("ghcache: host has no routable IPv4 address")
	}
	return a, nil
}

func LocalPeers() func(netip.Addr) bool {
	return peerFilter(localNetworks)
}

func peerFilter(load func() []netip.Prefix) func(netip.Addr) bool {
	var (
		mu   sync.Mutex
		nets []netip.Prefix
		at   time.Time
	)
	match := func(a netip.Addr) bool {
		for _, n := range nets {
			if n.Contains(a) {
				return true
			}
		}
		return false
	}
	return func(a netip.Addr) bool {
		if a.IsLoopback() {
			return true
		}
		mu.Lock()
		defer mu.Unlock()
		if match(a) {
			return true
		}
		if time.Since(at) < peerRefresh {
			return false
		}
		nets, at = load(), time.Now()
		return match(a)
	}
}

func localNetworks() []netip.Prefix {
	ifs, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var out []netip.Prefix
	for _, i := range ifs {
		addrs, err := i.Addrs()
		if err != nil {
			continue
		}
		_, berr := os.Stat(filepath.Join("/sys/class/net", i.Name, "bridge"))
		for _, a := range addrs {
			p, err := netip.ParsePrefix(a.String())
			if err != nil {
				continue
			}
			p = netip.PrefixFrom(p.Addr().Unmap(), p.Bits())
			if berr != nil {
				p = netip.PrefixFrom(p.Addr(), p.Addr().BitLen())
			}
			out = append(out, p.Masked())
		}
	}
	return out
}
