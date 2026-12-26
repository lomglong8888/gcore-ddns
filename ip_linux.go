//go:build linux

package main

import (
	"encoding/binary"
	"net"
	"syscall"
	"unsafe"
)

// 通过 netlink RTM_GETADDR 读取网卡地址，可拿到 Go 标准库 net.Interfaces 不暴露的
// IFA_F_* 标志位与 preferred_lft，用于识别「已废弃 / 临时 / DAD 未完成」的 IPv6 地址。
const (
	rtmGetAddr   = 22
	rtmNewAddr   = 20
	nlmsgDone    = 3
	nlmFRequest  = 0x01
	nlmFDump     = 0x300
	ifaAddress   = 1
	ifaLocal     = 2
	ifaCacheInfo = 6
	ifaFlags     = 8
)

type nlMsghdr struct {
	Len   uint32
	Type  uint16
	Flags uint16
	Seq   uint32
	Pid   uint32
}

type ifAddrmsg struct {
	Family    uint8
	Prefixlen uint8
	Flags     uint8
	Scope     uint8
	Index     uint32
}

func platformAddrs() []ifaceAddr {
	fd, err := syscall.Socket(syscall.AF_NETLINK, syscall.SOCK_RAW|syscall.SOCK_CLOEXEC, syscall.NETLINK_ROUTE)
	if err != nil {
		return nil
	}
	defer syscall.Close(fd)
	if err := syscall.Bind(fd, &syscall.SockaddrNetlink{Family: syscall.AF_NETLINK}); err != nil {
		return nil
	}

	req := struct {
		hdr  nlMsghdr
		addr ifAddrmsg
	}{}
	req.hdr.Len = uint32(unsafe.Sizeof(req))
	req.hdr.Type = rtmGetAddr
	req.hdr.Flags = nlmFRequest | nlmFDump
	req.hdr.Seq = 1
	sendBuf := unsafe.Slice((*byte)(unsafe.Pointer(&req)), unsafe.Sizeof(req))
	if err := syscall.Sendto(fd, sendBuf, 0, &syscall.SockaddrNetlink{Family: syscall.AF_NETLINK}); err != nil {
		return nil
	}

	names := map[int]string{}
	if ifs, err := net.Interfaces(); err == nil {
		for _, ifc := range ifs {
			names[ifc.Index] = ifc.Name
		}
	}

	var out []ifaceAddr
	buf := make([]byte, 32*1024)
	for {
		n, _, err := syscall.Recvfrom(fd, buf, 0)
		if err != nil || n <= 0 {
			return out
		}
		for off := 0; off+16 <= n; {
			mlen := int(binary.NativeEndian.Uint32(buf[off:]))
			if mlen < 16 || off+mlen > n {
				break
			}
			typ := binary.NativeEndian.Uint16(buf[off+4:])
			if typ == nlmsgDone {
				return out
			}
			if typ == rtmNewAddr && mlen >= 24 {
				family := buf[off+16]
				flags := uint32(buf[off+18])
				index := int(binary.NativeEndian.Uint32(buf[off+20:]))

				var local, addr net.IP
				var cache []byte
				extFlags, hasExt := uint32(0), false
				for aoff := off + 24; aoff+4 <= off+mlen; {
					alen := int(binary.NativeEndian.Uint16(buf[aoff:]))
					atype := binary.NativeEndian.Uint16(buf[aoff+2:])
					if alen < 4 || aoff+alen > off+mlen {
						break
					}
					payload := buf[aoff+4 : aoff+alen]
					switch atype {
					case ifaAddress:
						if family == syscall.AF_INET && len(payload) >= 4 {
							addr = net.IP(append([]byte(nil), payload[:4]...))
						} else if family == syscall.AF_INET6 && len(payload) >= 16 {
							addr = net.IP(append([]byte(nil), payload[:16]...))
						}
					case ifaLocal:
						if family == syscall.AF_INET && len(payload) >= 4 {
							local = net.IP(append([]byte(nil), payload[:4]...))
						} else if family == syscall.AF_INET6 && len(payload) >= 16 {
							local = net.IP(append([]byte(nil), payload[:16]...))
						}
					case ifaCacheInfo:
						cache = payload
					case ifaFlags:
						if len(payload) >= 4 {
							extFlags = binary.NativeEndian.Uint32(payload)
							hasExt = true
						}
					}
					aoff += (alen + 3) &^ 3
				}
				if hasExt {
					flags = extFlags
				}
				if len(cache) >= 8 {
					// preferred_lft 归零说明该地址已废弃（运营商换前缀后旧地址即处于此状态）
					if binary.NativeEndian.Uint32(cache[0:4]) == 0 {
						flags |= ifaFlagDeprecated
					}
				}
				// 点对点网卡（如 pppoe-wan）IPv4 的 IFA_ADDRESS 是对端地址，必须优先取 IFA_LOCAL
				ip := addr
				if family == syscall.AF_INET && local != nil {
					ip = local
				} else if ip == nil {
					ip = local
				}
				if name := names[index]; name != "" && ip != nil {
					out = append(out, ifaceAddr{Name: name, IP: ip, Flags: flags})
				}
			}
			off += (mlen + 3) &^ 3
		}
	}
}
