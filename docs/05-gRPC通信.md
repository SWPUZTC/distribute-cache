# gRPC 节点通信

在 `feat/grpc` 分支中，缓存节点之间的通信和对外查询接口都切换成了 gRPC 加 Protobuf，移除了早期学习阶段的 HTTP 实现（见 [HTTP 服务端](03-http请求.md)）。节点对外暴露 `/groupcache.GroupCache/Get` RPC 接口，同时复用 [peers.go](../peers.go#L5-L15) 中定义的 `PeerGetter` 和 `PeerPick` 接口，因此 [groupcache.go](../groupcache.go#L53-L112) 的核心查询与合并逻辑不需要耦合具体的网络协议。

## 协议定义与代码生成

协议文件位于 [groupcache.proto](../groupcachepb/groupcache.proto#L1-L20)，使用 `proto3` 语法定义请求、响应和 RPC 服务：

```protobuf
syntax = "proto3";

package groupcache;

option go_package = "geecache/groupcachepb;groupcachepb";

message GetRequest {
    string group = 1;
    string key = 2;
}

message GetResponse {
    bytes value = 1;
}

service GroupCache {
  rpc Get(GetRequest) returns (GetResponse);
}
```

这里有两个容易混淆的声明：

- `package groupcache` 是 Protobuf 的命名空间，决定最终生成的 RPC 方法全名 `/groupcache.GroupCache/Get`（见 [groupcache_grpc.pb.go](../groupcachepb/groupcache_grpc.pb.go#L23-L25)）。
- `option go_package = "geecache/groupcachepb;groupcachepb"` 只给 Go 代码生成器使用，决定生成代码的模块导入路径和 Go 包名。

在仓库根目录执行 `make proto`（[Makefile](../Makefile#L31-L34)），会调用 `protoc` 同时生成两个文件：

- [groupcache.pb.go](../groupcachepb/groupcache.pb.go) 包含 `GetRequest` 和 `GetResponse` 的 Go 结构体与序列化代码。
- [groupcache_grpc.pb.go](../groupcachepb/groupcache_grpc.pb.go) 包含 `GroupCacheClient`、`GroupCacheServer`、`UnimplementedGroupCacheServer` 和 `RegisterGroupCacheServer`。

## 服务端与节点池

[GRPCPool](../grpc.go#L18-L24) 同时承担两个角色。它通过值嵌入 `pb.UnimplementedGroupCacheServer` 实现 gRPC 服务端接口 `GroupCacheServer`，同时实现 [PeerPick](../peers.go#L11-L15) 为本地 `Group` 选出负责某个键的远端节点。

```go
type GRPCPool struct {
	pb.UnimplementedGroupCacheServer
	self        string
	peers       *consistenthash.Map
	mu          sync.RWMutex
	grpcGetters map[string]*grpcGetter
}
```

与 HTTP 阶段不同，节点地址统一使用纯 `host:port` 格式（例如 `127.0.0.1:8001`），不能带 `http://` 前缀，因为 `grpc.NewClient` 会把地址按 gRPC target 规则解析。

### 服务端 `Get` 的错误处理

[`(*GRPCPool).Get`](../grpc.go#L32-L51) 收到 RPC 请求后，先校验参数非空，再通过 `GetGroup` 找到缓存组并调用 `group.Get(ctx, key, ByteViewSink(&value))`。不同失败原因映射为对应的 gRPC 状态码：

| 场景 | 返回状态码 | 说明 |
| --- | --- | --- |
| `group` 或 `key` 为空 | `codes.InvalidArgument` | 请求参数非法 |
| `GetGroup` 未找到目标组 | `codes.NotFound` | 缓存组不存在 |
| 请求上下文已取消或超时 | `codes.Canceled` / `codes.DeadlineExceeded` | 由 `status.FromContextError(ctx.Err())` 转换 |
| `Getter` 回源返回业务错误 | `codes.Internal` | 服务端日志记录具体错误，对外返回 `cache lookup failed` |
| 查询成功 | `codes.OK` | 返回 `&pb.GetResponse{Value: value.ByteSlice()}` |

因为 `group` 和 `key` 直接放在 Protobuf 消息字段里传输，不再拼接到 URL 路径中，包含 `/`、空格或 `%` 的组名和键名都能原样传递，不需要做路径转义和拆分。

### 连接生命周期管理

HTTP 客户端按请求复用全局 `http.Client`，而 gRPC 为每个远端节点维护一条长期复用的 HTTP/2 `*grpc.ClientConn` 长连接，因此 `GRPCPool` 必须显式管理连接关闭：

1. [`(*GRPCPool).Set`](../grpc.go#L53-L87) 先规范化并去重节点列表，跳过 `addr == p.self` 避免给自己建连接，再为每个远端节点创建 `*grpcGetter`。如果中途任一节点建连失败，会立刻关闭本次已创建的所有连接并返回错误，不破坏旧哈希环。
2. 新环和客户端映射全部准备好后，加写锁替换 `p.peers` 和 `p.grpcGetters`，并取出旧的 `oldGetters`。
3. 释放写锁后调用 [`closeGRPCGetters`](../grpc.go#L117-L125) 逐个关闭旧连接，避免在持锁期间做关闭操作，也防止节点变更时泄漏连接。
4. 服务停机或测试结束时调用 [`(*GRPCPool).Close`](../grpc.go#L107-L115)，清空哈希环并关闭所有远端连接。

## 客户端调用

[grpcGetter](../grpc_getter.go#L16-L57) 封装指向单个远端节点的 `conn` 和 `pb.GroupCacheClient`，实现 [PeerGetter](../peers.go#L6-L8)：

1. [`newGRPCGetter`](../grpc_getter.go#L22-L35) 使用 `grpc.NewClient(addr, grpc.WithTransportCredentials(insecure.NewCredentials()))` 创建客户端连接。`grpc.NewClient` 采用惰性建连并在后续请求间复用 HTTP/2 连接，取代了已弃用的 `grpc.Dial`。
2. [`(*grpcGetter).Get`](../grpc_getter.go#L38-L50) 通过 `context.WithTimeout(ctx, 3*time.Second)` 为单次远程查询设置 3 秒默认超时。如果上游 `ctx` 本身带有更早的截止时间或取消信号，Go 会自动沿用更早的那个。
3. 远端响应返回后，直接把 `resp.GetValue()` 包装成 `ByteView{b: resp.GetValue()}` 返回。`proto.Unmarshal` 已为 `Value` 分配了独立切片，这里不需要再次拷贝。

## 跨节点查询与故障回退

以三节点 `127.0.0.1:8001`、`127.0.0.1:8002`、`127.0.0.1:8003` 为例，在当前 50 个虚拟节点加 `crc32` 配置下，`user:1` 的哈希负责人是 `8001`，`user:2` 的负责人是 `8002`。

客户端向 `8002` 查询 `user:1`，随后把 `8001` 停掉并再次向 `8002` 查询 `user:1` 时，实际执行流程如下：

```mermaid
sequenceDiagram
    participant C as cmd/client
    participant N2 as 节点 8002
    participant N1 as 节点 8001 (user:1 负责人)
    participant DB as 模拟数据库

    C->>N2: Get("userNames", "user:1")
    N2->>N2: 查本地 mainCache 未命中，PickPeer 选中 8001
    N2->>N1: gRPC Get("userNames", "user:1")
    N1->>N1: 查本地 mainCache 未命中，PickPeer 为本机
    N1->>DB: 查询 user:1
    DB-->>N1: Tom
    N1->>N1: 写入 8001 的 mainCache
    N1-->>N2: GetResponse{Value: "Tom"}
    N2-->>C: Tom

    Note over N1: kill 停掉 8001

    C->>N2: Get("userNames", "user:1")
    N2->>N2: 本地未命中，静态哈希环仍算出 8001
    N2--xN1: gRPC Dial 失败 (connection refused)
    N2->>DB: 触发本地回退，8002 查询 user:1
    DB-->>N2: Tom
    N2->>N2: 写入 8002 的 mainCache
    N2-->>C: Tom
```

这里有一个容易误解的点。停掉 `8001` 之后，一致性哈希环**不会**自动把 `user:1` 重新算到 `8003`。因为 [cmd/server/main.go](../cmd/server/main.go#L28-L41) 传入的节点列表是启动时写死的静态切片，运行期没有服务发现去调用 `pool.Set(...)` 把 `8001` 从环上摘除。

因此存活节点在 `8001` 宕机后的行为是：

- 请求发给 `8002`，`8002` 连 `8001` 失败后，在 [`Group.load`](../groupcache.go#L88-L106) 里触发本地回退，由 `8002` 自己查库并写入 `8002` 的 `mainCache`。再次查 `8002` 会直接命中本地缓存。
- 如果接着把请求发给 `8003`，`8003` 的哈希环里同样还留着 `8001`，它连 `8001` 失败后也会在 `8003` 本地查一次库。
- 如果调用方自己主动取消了 `ctx`，[`Group.load`](../groupcache.go#L94-L96) 会直接返回 `ctx.Err()`，跳过本地回退。

只有在接入外部服务发现（例如 etcd 或 Kubernetes Endpoints）并触发存活节点重新调用 `pool.Set(...)` 重建哈希环后，原本属于 `8001` 的键才会顺延到环上下一个存活节点。

## 本地启动与验证

服务端入口在 [cmd/server/main.go](../cmd/server/main.go#L18-L73)，通过 `net.Listen("tcp", *addr)` 启动 `grpc.NewServer()`，注册 `GRPCPool`，并在收到 `SIGINT` 或 `SIGTERM` 时调用 `srv.GracefulStop()` 和 `pool.Close()` 优雅退出。因为不再提供 HTTP 接口，仓库新增了轻量命令行客户端 [cmd/client/main.go](../cmd/client/main.go#L15-L43) 用于手工查询。

在两个终端中按下面步骤验证三节点集群：

1. 在终端 1 启动三个 gRPC 节点，记录打印出的端口和 PID：

```bash
make run
```

2. 在终端 2 连续查询两次 `user:1`（入口打到 `8002`）：

```bash
make query ADDR=127.0.0.1:8002 KEY=user:1
make query ADDR=127.0.0.1:8002 KEY=user:1
```

两次都会输出 `Tom`，终端 1 中只有 `[8001]` 打印一次 `查询数据库: "user:1"`，第二次查询直接命中 `8001` 的本地缓存。

3. 停掉负责 `user:1` 的 `8001` 进程，再查一次 `8002`：

```bash
kill <8001 的 PID>
make query ADDR=127.0.0.1:8002 KEY=user:1
```

终端 2 仍输出 `Tom`，终端 1 会出现 `[8002]` 的 `远程查询失败，改为本地加载` 和 `[8002] 查询数据库: "user:1"` 日志。如果要测 `user:2`（负责人为 `8002`），可以反过来先查 `8001` 再停掉 `8002`。

4. 运行全量静态检查与竞态测试（测试在 [grpc_test.go](../grpc_test.go#L16-L32) 中使用 `127.0.0.1:0` 分配临时端口并在 `t.Cleanup` 中关闭服务端与连接池）：

```bash
go vet ./...
go test -race -count=1 -v ./...
```

## 与 HTTP 阶段实现的主要差异

| 维度 | HTTP 阶段（`main` 分支） | gRPC 阶段（`feat/grpc` 分支） |
| --- | --- | --- |
| 传输与编码 | HTTP/1.1 + 原始字节流 | HTTP/2 + Protobuf（`GetRequest`/`GetResponse`） |
| 节点地址格式 | 带协议前缀（`http://127.0.0.1:8001`） | 纯 `host:port`（`127.0.0.1:8001`） |
| 参数传递 | 拼进 URL 路径，需 `PathEscape` 与 `EscapedPath` 解析 | 结构化 Protobuf 字段，原生支持 `/`、空格和 `%` |
| 错误语义 | HTTP 状态码（`400`、`404`、`405`、`500`） | gRPC 状态码（`InvalidArgument`、`NotFound`、`Internal`、`Canceled`） |
| 连接管理 | 复用全局 `http.Client`，非 200 需排空响应体 | 每个节点一条 `*grpc.ClientConn`，变更和退出时显式 `Close()` |
| 手工调试方式 | `curl http://127.0.0.1:8002/_groupcache/userNames/user:1` | `make query ADDR=127.0.0.1:8002 KEY=user:1` |
