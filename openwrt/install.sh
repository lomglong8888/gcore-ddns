#!/bin/sh
# 在 OpenWrt 路由器上安装 gcore-ddns
# 用法：sh install.sh <与路由器架构匹配的 gcore-ddns 二进制>
# 例如：sh install.sh ./gcore-ddns-linux-mipsle-softfloat

set -e

BIN="${1:-}"
DIR="$(cd "$(dirname "$0")" && pwd)"

if [ -z "$BIN" ] || [ ! -f "$BIN" ]; then
	echo "用法: sh install.sh <gcore-ddns 二进制文件>"
	echo "常见架构："
	echo "  mt7621 / mt7620 (ramips)  -> gcore-ddns-linux-mipsle-softfloat"
	echo "  ath79 (mips 大端)         -> gcore-ddns-linux-mips-softfloat"
	echo "  ipq40xx / ipq806x (armv7)-> gcore-ddns-linux-armv7"
	echo "  mt7622 / filogic / ipq60xx-> gcore-ddns-linux-arm64"
	echo "  x86_64                    -> gcore-ddns-linux-amd64"
	exit 1
fi

if [ "$(id -u)" != "0" ]; then
	echo "请使用 root 身份运行"
	exit 1
fi

/etc/init.d/gcore-ddns stop 2>/dev/null || true

cp "$BIN" /usr/bin/gcore-ddns
chmod 755 /usr/bin/gcore-ddns

cp "$DIR/gcore-ddns.init" /etc/init.d/gcore-ddns
chmod 755 /etc/init.d/gcore-ddns

mkdir -p /etc/gcore-ddns

if [ ! -f /etc/config/gcore-ddns ]; then
	cp "$DIR/gcore-ddns.config" /etc/config/gcore-ddns
fi

/etc/init.d/gcore-ddns enable
/etc/init.d/gcore-ddns restart

echo "安装完成。"
echo "浏览器访问 http://<路由器IP>:9876 填写 Gcore API Token 与域名记录"
echo "查看日志：logread -e gcore-ddns  或  logread -f"
