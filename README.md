# port-probe

TCP 端口连通性检测工具。通过控制通道协调 server/client，依次检测指定端口范围的可达性并生成报告。

## 工作原理

```
┌────────┐  控制通道 (TCP长连接)  ┌────────┐
│ Server │◄──────────────────────►│ Client │
└───┬────┘                        └───┬────┘
    │                                 │
    │  1. Server 监听 probe 端口       │
    │  2. 通知 Client 尝试连接         │
    │                                 │
    │  3. Client TCP 连接 probe 端口   │
    │◄────────────────────────────────┤
    │                                 │
    │  4. Client 报告结果              │
    │◄─────────(控制通道)─────────────┤
    │                                 │
    │  5. 下一个端口...               │
```

典型用途：验证防火墙规则、网络策略、端口转发是否生效。

## 快速开始

```bash
# 编译
./build.sh

# 在目标机器上启动 server
./port-probe-server -config config.yaml

# 在源机器上启动 client
./port-probe-client -host <server-ip> -port 9000
```

## 配置文件

`config.yaml`:

```yaml
control_port: 9000
bind_address: "0.0.0.0"
timeout: 5
ports:
  - start: 8001
    end: 8010
```

| 字段 | 说明 | 默认值 |
|------|------|--------|
| `control_port` | 控制通道端口 | 9000 |
| `bind_address` | 监听地址 | 0.0.0.0 |
| `timeout` | 每个端口探测超时（秒） | 5 |
| `ports` | 待检测端口范围列表 | - |

## 命令行参数

### Server

```
port-probe-server [flags]
  -config string   配置文件路径 (default "config.yaml")
  -version         显示版本信息
```

### Client

```
port-probe-client [flags]
  -host string     Server 地址 (default "127.0.0.1")
  -port int        Server 控制端口 (default 9000)
  -timeout int     探测超时秒数 (default 5)
  -version         显示版本信息
```

## 输出示例

```
========== Port Probe Report ==========
Total ports: 10
Passed: 7, Failed: 3
----------------------------------------
  [OK]   port 8001
  [OK]   port 8002
  [OK]   port 8003
  [FAIL] port 8004 - dial tcp 192.168.1.10:8004: i/o timeout
  [OK]   port 8005
  [FAIL] port 8006 - dial tcp 192.168.1.10:8006: connection refused
  [OK]   port 8007
  [OK]   port 8008
  [FAIL] port 8009 - dial tcp 192.168.1.10:8009: i/o timeout
  [OK]   port 8010
========================================
```

## 编译

```bash
# 本地编译
go build ./cmd/server
go build ./cmd/client

# 跨平台编译（macOS arm64 / Linux amd64 / Windows amd64）
./build.sh

# 指定版本号
VERSION=v1.0.0 ./build.sh
```

## 安全说明

- 控制通道无认证机制，仅适用于可信网络环境
- 如需在非可信网络使用，建议通过 SSH 隧道或 VPN 保护控制通道
- `bind_address` 默认为 `0.0.0.0`，生产环境建议绑定具体 IP

## 协议设计

Server 与 Client 通过换行分隔的 JSON 消息通信：

| 消息类型 | 方向 | 说明 |
|----------|------|------|
| `ready` | Client → Server | 客户端就绪 |
| `probe` | Server → Client | 通知探测指定端口 |
| `probe_ok` | Client → Server | 端口连通 |
| `probe_fail` | Client → Server | 端口不通 |
| `done` | Server → Client | 所有端口检测完毕 |

协议保护机制：
- 消息大小限制 4096 字节
- 握手和每轮探测均有超时保护
- 端口字段校验防止消息错位
- 协议异常时 session 级别中止，避免状态机失步

## License

MIT
