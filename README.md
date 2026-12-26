# GcoreDDNS — 内网轻量 Gcore DNS DDNS

极简、零第三方依赖的 Go 单文件 DDNS 工具：定时检测本机 / 路由器网卡的 IPv4 / IPv6 地址，变化时通过 **Gcore DNS API v2** 更新 A / AAAA 记录，自带一个仿古早风格的极简 Web 界面。

> **⚠️ 安全须知（务必阅读）**
>
> - **没有任何登录认证 / 密码保护**：任何能访问到监听端口的人都可以打开网页查看配置（含 Gcore API Token 明文）、修改配置、触发更新、清空日志。
> - **HTTP 明文传输**：Web 界面与 API 均为纯 HTTP，无 TLS，Token 与配置在局域网内明文传输。
> - **仅限内网使用**：请只监听在可信内网（默认 `:9876` 所有网卡），**不要**通过端口映射 / 反向代理 / 公网 IP 暴露到互联网。OpenWrt 默认防火墙会拦截 WAN 入站，不要为其开放 WAN 端口。
> - 配置文件 `config.json` 内含 Gcore Token，进程以 `0600` 权限写入（仅属主可读）；请限制该文件与所在目录的访问权限。
> - 如确需跨网段 / 远程访问，请自行在前面加一层带认证的 HTTPS 反向代理或走内网 VPN。

---

## 功能特性

- **Gcore DNS API v2**：使用永久 API 密钥（`Authorization: APIKey <token>`），支持 A / AAAA 记录，按 RRset 整条覆盖写入
- **双栈 IP 获取**：IPv4 / IPv6 可独立启用；来源可选「指定网卡 / 自动第一块可用网卡」或「URL 提取」（纯文本、JSON 字段、正则）
- **智能 IPv6 选择**：Linux / OpenWrt 下通过 netlink 读取地址标志，跳过 `deprecated` / `tentative` / `optimistic` / `dadfailed` 地址，临时地址让位，公网地址优先于 ULA
- **只在变化时写 DNS**：IP 未变化不调用 API；失败记录会在下一轮自动重试（即使 IP 未变）
- **热生效**：Web 保存配置后立即生效并触发一次检查，无需重启进程（监听端口除外）
- **极简前端**：单个内嵌 HTML，无框架、无外部资源，三个页签（状态 / 配置 / 日志），移动端自适应（≤640px 表格卡片化）
- **资源占用低**：单静态二进制（裁剪后约 7–8 MB），路由器上常驻 RSS 约 8–15 MB，空闲 CPU 接近 0
- **日志仅存内存**：最多 100 条环形缓冲，不写磁盘，可手动清空
- **OpenWrt 支持**：提供 procd 启动脚本、UCI 配置、一键安装脚本与多架构预编译二进制

---

## 目录结构

```
.
├── main.go            入口：参数解析、信号处理、HTTP 服务生命周期
├── app.go             调度循环、状态聚合、记录同步、内存日志
├── gcore.go           Gcore DNS API v2 最小客户端（仅标准库 net/http）
├── ip.go              IP 获取与提取（网卡 / URL、IPv4/IPv6 过滤与优选）
├── ip_linux.go        Linux 网卡地址枚举（netlink RTM_GETADDR，读取地址标志）
├── ip_other.go        非 Linux 平台回退实现（net.Interfaces）
├── config.go          配置结构、默认值、规范化、校验、读写（原子写入）
├── web.go             HTTP 路由与 JSON API、embed 前端
├── web/index.html     单文件前端（内联 CSS/JS、SVG data-URI 图标）
├── ddns_test.go       单元测试
├── openwrt/
│   ├── gcore-ddns.init     procd 启动脚本（安装为 /etc/init.d/gcore-ddns）
│   ├── gcore-ddns.config   UCI 配置（安装为 /etc/config/gcore-ddns）
│   └── install.sh          路由器一键安装脚本
├── go.mod             module gcore-ddns，go 1.22，无任何 require 依赖
├── gcore-ddns.exe                   Windows amd64
├── gcore-ddns-linux-amd64           Linux x86_64
├── gcore-ddns-linux-arm64           Linux arm64（mt7622 / filogic / ipq60xx）
├── gcore-ddns-linux-armv7           Linux armv7（ipq40xx / ipq806x）
├── gcore-ddns-linux-mipsle-softfloat Linux mipsle（mt7621 / mt7620，ramips）
└── gcore-ddns-linux-mips-softfloat   Linux mips 大端（ath79）
```

---

## 快速开始

### 直接运行（Windows / Linux 通用）

```bash
./gcore-ddns                                   # 默认读取当前目录 config.json，监听 :9876
./gcore-ddns -c /etc/gcore-ddns/config.json    # 指定配置文件
./gcore-ddns -listen 9876                      # 覆盖监听地址（9876 等价于 :9876）
./gcore-ddns -v                                # 打印版本号
```

首次运行会自动生成默认 `config.json`（监听 `:9876`、间隔 300 秒、TTL 300、IPv4 启用、IPv6 关闭、空 Token、空记录）。

浏览器打开 `http://<本机IP>:9876`：

1. 进入「配置」页，填入 Gcore API Token（在 Gcore 控制台账户设置 → API tokens 创建的**永久**密钥，不是 OAuth 临时令牌），点「测试连接」确认可用
2. 按需选择 IP 获取方式（网卡或 URL）
3. 在「域名记录」中添加 主域名(zone)、主机记录（`@`、子域名或完整域名）、类型（A / AAAA）
4. 点「保存」，立即执行一次检查并更新
5. 回到「状态」页查看当前 IP、同步状态与「立即更新」

> 若路由器拨号获取公网 IPv6，把 IPv6 网卡选为 `pppoe-wan`（或填「自动」让它取第一块有地址的可用网卡）。注意「自动」可能选到 `br-lan` 的内网地址，建议按需显式指定网卡。

---

## 配置项（config.json）

```json
{
  "listen": ":9876",
  "token": "你的 Gcore API Token",
  "api_base": "",
  "interval": 300,
  "ttl": 300,
  "ipv4": { "enabled": true, "iface": "", "url": "" },
  "ipv6": { "enabled": true, "iface": "pppoe-wan", "url": "" },
  "records": [
    { "zone": "example.com", "name": "nas", "type": "AAAA", "enabled": true }
  ]
}
```

| 字段 | 说明 | 默认 / 约束 |
|---|---|---|
| `listen` | Web 监听地址，可填 `9876` 或 `0.0.0.0:9876` | `:9876`；纯数字自动补 `:`；**修改需重启进程生效** |
| `token` | Gcore 永久 API 密钥（`APIKey` 方式鉴权） | 空时更新会报「未配置 API Token」 |
| `api_base` | Gcore API 基地址，留空用官方地址 | `https://api.gcore.com/dns/v2` |
| `interval` | 检查间隔（秒） | 300；范围 10–86400 |
| `ttl` | 写入记录的 TTL（秒） | 300；上限 86400 |
| `ipv4` / `ipv6` | `enabled` 开关、`iface` 网卡名（空=自动）、`url` 获取地址（非空时优先于网卡） | IPv4 默认启用，IPv6 默认关闭 |
| `records` | 记录列表：`zone` 主域名、`name` 主机记录、`type` A/AAAA、`enabled` 是否启用 | `name` 支持 `@`（zone 本身）、子域名、完整 FQDN；大小写与首尾点会被规范化 |

校验规则：zone 与 FQDN 必须是合法主机名（字母/数字/`-`/`_`，允许 `*` 通配，标签 ≤63、总长 ≤253）；URL 必须是 `http://` 或 `https://`。配置写入采用「写临时文件 + rename」的原子替换，权限 `0600`。

---

## 技术细节

### 整体架构

- **单进程单二进制**：Go 1.22，仅使用标准库，`go.mod` 无任何第三方依赖；前端通过 `//go:embed web/index.html` 内嵌进二进制
- **并发模型**：主 goroutine 跑 HTTP 服务；`go app.Run(ctx)` 跑调度循环；检查时 IPv4/IPv6 获取各开一个 goroutine 并行；共享状态用 `sync.RWMutex` / `sync.Mutex` 保护
- **优雅退出**：`signal.NotifyContext` 捕获 SIGINT/SIGTERM，停止调度、3 秒内 `srv.Shutdown`
- **HTTP 服务**：`ReadHeaderTimeout: 10s`，`/` 与所有 JSON 响应带 `Cache-Control: no-store`，POST body 用 `http.MaxBytesReader` 限制（配置 1 MB、测试 64 KB）

### 调度与重试

```
启动 → check(force=false) → 循环：等待 min(interval 定时器, Trigger 通道)
```

- 启动时立即检查一次；之后按 `interval` 秒检查
- 触发来源：定时器、保存配置（`Trigger(false)`）、手动「立即更新」（`Trigger(true)`，忽略缓存强制写 RRset）
- `reqCh` 容量为 1，已有排队任务时 `POST /api/run` 返回 `409`
- **跳过逻辑**：`!force && 上次成功 && 上次写入的 IP == 当前 IP` 才跳过；因此失败记录（`OK=false`）每轮都会重试，即使 IP 未变
- 单条记录失败不影响同轮其他记录；每条记录每轮只尝试一次
- 检查中再次触发会被忽略（`checking` 标志），`/api/status` 的 `checking` 字段供前端显示「更新中…」
- 记录状态（`last_ip` / `last_time` / `ok` / `err`）只存在内存中，**重启后首次检查会重新写一遍所有启用的记录**（`force=false` 但 `OK=false`）

### IP 获取与 IPv6 优选

- **网卡模式**：`iface` 为空时按顺序取第一块「可用」网卡（排除 loopback、未 up、无对应地址族地址）；IPv4 跳过链路本地 `169.254.0.0/16`，IPv6 跳过链路本地 `fe80::/10`
- **Linux / OpenWrt 实现（ip_linux.go）**：直接用 `AF_NETLINK` 的 `RTM_GETADDR` dump 地址，解析 `ifa_flags` / `ifa_flags_ext`，规则：
  1. 跳过 `IFA_F_DEPRECATED`（运营商换前缀后旧地址立即被忽略）、`IFA_F_TENTATIVE`（DAD 未完成）、`IFA_F_OPTIMISTIC`、`IFA_F_DADFAILED`
  2. 稳定地址优先于隐私扩展 `IFA_F_TEMPORARY` 地址
  3. 全球单播地址优先于 ULA（`fc00::/7`）
  4. 剩余多条保持内核返回顺序取第一条
  5. 点对点网卡（如 `pppoe-wan`）IPv4 优先取 `IFA_LOCAL`，避免拿到对端地址
- **非 Linux 回退（ip_other.go）**：用标准库 `net.Interfaces()`，无法读取标志位，按顺序取第一条可用地址
- **URL 模式**：HTTP GET（超时 10 秒），从响应体提取地址——支持纯文本、JSON 中的 IP 字段、正则匹配；IPv4/IPv6 各用独立请求
- **失败重试**：获取失败会记入状态与日志，下一轮检查自动重试；`/api/status` 中 `ipv4_err` / `ipv6_err` 保留错误原因

### Gcore API 交互

- 写入：`PUT {api_base}/zones/{zone}/{fqdn}/{type}`
  - Header：`Authorization: APIKey <token>`、`Accept: application/json`、`Content-Type: application/json`
  - Body：`{"ttl": 300, "resource_records": [{"content": ["<ip>"], "enabled": true}]}`
  - **注意**：这是整条 RRset 覆盖写，同一 `zone + fqdn + type` 原有的多条记录会被替换为当前这一条
- 测试连接：`GET {api_base}/zones?limit=1`，用于校验 Token 与 API 地址
- HTTP 客户端超时 15 秒；响应体最多读取 1 MB；非 2xx 时截取响应前 300 字节作为错误信息（如 `gcore 返回 HTTP 401: {"error":"invalid or expired permanent token"}`）
- Token 类型说明：只支持 Gcore **永久 API 密钥**（`APIKey`）；OAuth 临时令牌（`Bearer`）会在过期后报 401

### HTTP API（均无鉴权）

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/` | 内嵌前端页面 |
| GET | `/api/status` | 运行状态、当前 IP、记录同步状态、网卡列表、最近 100 条日志 |
| GET | `/api/config` | 当前配置（**含 Token 明文**） |
| POST | `/api/config` | 校验并保存配置（原子写入），热生效并触发一次检查 |
| POST | `/api/run` | 触发一次强制更新；已有排队任务返回 409 |
| POST | `/api/test` | 用请求里的 `token` / `api_base` 测试 Gcore 连通性 |
| POST | `/api/logs/clear` | 清空内存日志缓冲 |

### 日志

- 进程内环形缓冲，最多 **100 条**，超出丢弃最旧；**不写入任何文件**（非持久化存储），重启即清空
- 级别：`INFO` / `OK` / `WARN` / `ERROR`；「状态」页表格中同步失败只显示「✗ 同步失败」，具体错误只进日志与 `/api/status` 的 `state.err`
- 同时写到标准输出；OpenWrt 下 procd 将 stdout/stderr 交给 `logd`（`logread -e gcore-ddns` 查看，日志在 `/tmp` tmpfs 中，不占 flash）

### 前端

- 单 HTML 文件，内联全部 CSS/JS，无外部请求；图标为内联 SVG data URI
- 三个页签：状态（键值对 + 同步表格 + 刷新/立即更新）、配置（表单 + 域名记录表格）、日志（自动滚动 + 清空）
- 每 2.5 秒轮询 `/api/status` 刷新状态与日志；保存配置后立即刷新
- 响应式：`≤640px` 时表格转为卡片式堆叠（字段名左、值右），输入框字号 16px 避免 iOS 聚焦放大，日志框高度 `62vh`
- `scrollbar-gutter: stable` 固定预留滚动条槽位，避免长页面与短页面顶栏错位

### 二进制体积与资源占用

- 构建参数 `-trimpath -ldflags "-s -w"` 已去除符号表与 DWARF（未裁剪约 11 MB → 裁剪后 7–8 MB）
- 体积主要来自 Go 运行时 + 标准库 `net/http` / `crypto/tls` / `crypto/x509`（HTTPS 请求必需）整包链入，业务代码 + 内嵌 HTML 合计不到 60 KB
- 实测：Windows 空闲工作集约 14 MB（处理请求后约 19 MB 随后回落）；OpenWrt 路由器上 VmRSS 约 8 MB，8–15 个线程；空闲 CPU 0%，每轮检查只在变化时发起一次 HTTPS PUT
- 日志只存内存、配置只有几 KB，不存在持续增长

---

## 构建

要求 Go 1.22+，无第三方依赖，无需联网拉包。

```bash
go vet ./...
go test ./...
go build -trimpath -ldflags "-s -w" -o gcore-ddns .
```

交叉编译全部目标平台（PowerShell）：

```powershell
$targets = @(
  @{os='windows';arch='amd64';arm='';mips='';out='gcore-ddns.exe'},
  @{os='linux';arch='amd64';arm='';mips='';out='gcore-ddns-linux-amd64'},
  @{os='linux';arch='arm64';arm='';mips='';out='gcore-ddns-linux-arm64'},
  @{os='linux';arch='arm';arm='7';mips='';out='gcore-ddns-linux-armv7'},
  @{os='linux';arch='mipsle';arm='';mips='softfloat';out='gcore-ddns-linux-mipsle-softfloat'},
  @{os='linux';arch='mips';arm='';mips='softfloat';out='gcore-ddns-linux-mips-softfloat'}
)
$env:CGO_ENABLED='0'
foreach ($t in $targets) {
  $env:GOOS=$t.os; $env:GOARCH=$t.arch; $env:GOARM=$t.arm; $env:GOMIPS=$t.mips
  go build -trimpath -ldflags "-s -w" -o $t.out .
}
```

> 仅支持 32 位软浮点 mips / mipsle（`GOMIPS=softfloat`），覆盖 OpenWrt 常见路由器。

---

## 部署到 OpenWrt

把 `openwrt/` 目录与对应架构的二进制上传到路由器（如 `/tmp/gcore-ddns/`），然后：

```sh
cd /tmp/gcore-ddns
sh openwrt/install.sh ./gcore-ddns-linux-mipsle-softfloat
```

| 典型设备 | 使用二进制 |
|---|---|
| mt7621 / mt7620（ramips） | `gcore-ddns-linux-mipsle-softfloat` |
| ath79（mips 大端） | `gcore-ddns-linux-mips-softfloat` |
| ipq40xx / ipq806x（armv7） | `gcore-ddns-linux-armv7` |
| mt7622 / filogic / ipq60xx | `gcore-ddns-linux-arm64` |
| x86_64 软路由 | `gcore-ddns-linux-amd64` |

安装脚本会：停止旧实例 → 复制二进制到 `/usr/bin/gcore-ddns`（755）→ 安装 `/etc/init.d/gcore-ddns`（755）→ 创建 `/etc/gcore-ddns/` → 首次安装时写入 `/etc/config/gcore-ddns` → `enable` 并 `restart`。

### procd 与 UCI 说明

- `/etc/init.d/gcore-ddns`：`USE_PROCD=1`，启动命令 `/usr/bin/gcore-ddns -c /etc/gcore-ddns/config.json`（UCI 里配置了 `listen` 时追加 `-listen`）
- 崩溃自动拉起：`procd_set_param respawn 3600 5 5`（3600 秒内最多拉起 5 次，间隔 5 秒）
- stdout/stderr 交给 syslog：`logread -e gcore-ddns` / `logread -f`
- 修改 `/etc/config/gcore-ddns` 自动触发 reload（`procd_add_reload_trigger`），reload 即 stop + start
- `/etc/config/gcore-ddns` 字段：`main.enabled`（默认 1）、`main.config_file`（默认 `/etc/gcore-ddns/config.json`）、`main.listen`（可选覆盖）
- 常用命令：`/etc/init.d/gcore-ddns start|stop|restart|enable|disable`
- 监听 `:9876` 仅局域网可访问（OpenWrt 默认防火墙拦截 WAN 入站）；**再次强调：不要把该端口暴露到公网**

---

## 测试

`go test ./...` 覆盖：

- 配置：监听地址规范化（`9876` → `:9876`）、FQDN 归一化（`@` / 子域名 / 完整域名 / 大小写）、校验规则、默认值
- Gcore 客户端：请求方法 / 路径 / 鉴权头 / 请求体格式、非 2xx 错误信息截断
- IP 提取：纯文本 / JSON / 正则；IPv6 选择（deprecated 跳过、临时地址让位、公网优先 ULA）
- 调度逻辑：IP 未变不调 API、失败后同 IP 也会重试、`force` 强制写、日志环形缓冲上限与清空

---

## 已知限制与设计取舍

- **无认证、无 HTTPS**：见顶部安全须知，仅内网使用
- **RRset 覆盖**：同一 `zone + fqdn + type` 在 Gcore 上的多条记录会被覆盖为当前一条；如需多条请拆成不同主机记录
- **日志不持久化**：仅内存 100 条，重启清空；需要长期日志请依赖 OpenWrt syslog 或自行收集 stdout
- **状态不持久化**：记录同步状态在内存中，进程重启后首次检查会重写一次所有启用记录
- **监听端口需重启**：`listen` 修改保存后需重启进程生效（其余配置热生效）
- **非 Linux 平台**：无法读取 IPv6 地址标志（deprecated / tentative 等），多条候选时按接口顺序取第一条
- **URL 提取依赖响应格式**：优先纯文本 IP，其次 JSON 字段，再次正则；不保证覆盖所有复杂响应
- **依赖系统时间**：界面上的运行时长、下次检查倒计时基于本机时钟

---

## 开源协议

本项目采用 [MIT License](LICENSE) 开源。
