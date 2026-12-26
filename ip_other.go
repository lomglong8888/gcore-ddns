//go:build !linux

package main

import "net"

// 非 Linux 平台通过标准库枚举网卡地址，不携带 IFA_F_* 标志位。
func platformAddrs() []ifaceAddr {
	ifs, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var out []ifaceAddr
	for _, ifc := range ifs {
		addrs, err := ifc.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			if ipnet, ok := a.(*net.IPNet); ok {
				out = append(out, ifaceAddr{Name: ifc.Name, IP: ipnet.IP})
			}
		}
	}
	return out
}
