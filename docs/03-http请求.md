# HTTP 服务端如何查询单机缓存

当你请求 `GET /_groupcache/userNames/user:1` 时，`HTTPPool` 从路径中读出缓存组名 `userNames` 和键 `user:1`，再调用 `Group.Get`。客户端收到的是昵称 `Tom`。是否需要查数据库，仍由[单机缓存](02-缓存架构设计.md)决定。

## 启动时注册缓存组，收到请求时按名称查找

在项目根目录执行 `make run`，[Makefile](../Makefile#L6-L7) 会运行 `go run ./cmd/server/main.go`。[程序入口](../cmd/server/main.go#L11-L30)按顺序做两件事：

1. 调用 `geecache.NewGroup` 注册名为 `userNames` 的缓存组，容量为 1024 字节。它的 `Getter` 从模拟数据库 `users` 中读取昵称。
2. 调用 `http.ListenAndServe("127.0.0.1:8000", &geecache.HTTPPool{})`，开始接收本机发来的 HTTP 请求。

`*HTTPPool` 实现了 `net/http` 的 `Handler` 接口。每次收到请求，Go 的 HTTP 服务都会调用它的 [`ServeHTTP`](../http.go#L15-L57) 方法。

```go
type Handler interface {
	ServeHTTP(ResponseWriter, *Request)
}
```

为什么 `HTTPPool` 是空结构体？[`NewGroup`](../groupcache.go#L32-L48) 已经把缓存组保存在 `groups` 中。`ServeHTTP` 只要调用 `GetGroup("userNames")`，就能找到启动时创建的那个 `Group`。多个请求共享同一份缓存，各自用局部变量接收查询结果。

## 从请求路径中取出组名和键

[`ServeHTTP`](../http.go#L15-L41) 先检查路径前缀，再检查请求方法。对于合法的 `GET` 请求，路径的拆分过程如下：

| 操作 | 结果 |
| --- | --- |
| 读取 `r.URL.Path` | `/_groupcache/userNames/user:1` |
| `strings.CutPrefix(r.URL.Path, defaultBasePath)` | 去掉 `/_groupcache/`，剩下 `userNames/user:1` |
| `strings.Cut(path, "/")` | `groupName` 为 `userNames`，`key` 为 `user:1` |

`strings.Cut` 只在第一个斜杠处分割。因此 `userNames/user/2` 中的键是完整的 `user/2`。示例数据库里存的是 `user:2`，这两个键不同。

## 同一个昵称，为什么第二次不用查数据库

找到缓存组后，HTTP 处理器用 [`ByteViewSink`](../sinks.go#L46-L74) 指定结果写入哪个变量：

```go
var value ByteView
err := group.Get(r.Context(), key, ByteViewSink(&value))
```

`r.Context()` 把请求的取消信号传给 `Group.Get`。如果 `Getter` 使用这个上下文查询数据库，客户端断开连接时，数据库操作也有机会提前结束。

假设服务刚启动，你依次发送两次相同的请求：

```mermaid
sequenceDiagram
    participant C as 客户端
    participant H as HTTPPool
    participant G as Group
    participant D as Getter

    C->>H: GET /_groupcache/userNames/user:1
    H->>G: Get(ctx, "user:1", dest)
    G->>G: 本地缓存未命中
    G->>D: 查询 user:1
    D->>D: 从 users 读出 Tom，调用 dest.SetString("Tom")
    D-->>G: 返回 nil
    G->>G: 调用 dest.view() 取出视图并写入本地缓存
    G-->>H: 查询成功，value 已有结果
    H-->>C: 200 Tom

    C->>H: GET /_groupcache/userNames/user:1
    H->>G: Get(ctx, "user:1", dest)
    G->>G: 缓存命中，将已有视图写入 dest
    G-->>H: 查询成功，value 已有结果
    H-->>C: 200 Tom
```

两次响应的内容相同。区别在于第一次由 `Getter` 填充 `value`，第二次由 [`Group.Get`](../groupcache.go#L61-L85) 调用 `setSinkView` 填充 `value`。HTTP 处理器只需检查 `err`，无需再判断缓存是否命中。

你可以在另一个终端连续执行下面两条命令：

```bash
curl -sS -w '\n' http://127.0.0.1:8000/_groupcache/userNames/user:1
curl -sS -w '\n' http://127.0.0.1:8000/_groupcache/userNames/user:1
```

两次都输出 `Tom`。服务端只打印一次 `查询数据库: "user:1"`，因为这条日志写在 `Getter` 里。

## 为什么用 `ByteView.WriteTo` 写响应

[`http.ResponseWriter`](https://pkg.go.dev/net/http#ResponseWriter) 实现了 `io.Writer` 接口，所以可以直接传给 [`ByteView.WriteTo`](../byteview.go#L133-L145)：

```go
w.Header().Set("Content-Type", "application/octet-stream")
if _, err := value.WriteTo(w); err != nil {
	log.Printf("write response: %v", err)
}
```

如果写成 `w.Write(value.ByteSlice())`，`ByteSlice()` 会先复制整份缓存内容。`WriteTo` 可以直接把内部的字节切片传给 `w.Write`，或用 `io.WriteString` 写出字符串。这样就省去了为调用者准备可修改副本的步骤。

响应头要在写入正文之前设置。第一次写入时，`net/http` 默认发送 `200 OK`。如果写到一半出错，服务端已经无法把状态码改成 `500`，所以这里只记录错误。

## 如何根据状态码判断请求在哪一步失败

| 请求示例 | 状态码 | 原因 |
| --- | --- | --- |
| `GET /userNames/user:1` | `404` | 路径缺少 `/_groupcache/` 前缀 |
| `POST /_groupcache/userNames/user:1` | `405` | 只支持 `GET`，响应头包含 `Allow: GET` |
| `GET /_groupcache/userNames/` | `400` | 缺少键。组名为空或缺少分隔符也会返回 `400` |
| `GET /_groupcache/missing/user:1` | `404` | `GetGroup` 找不到名为 `missing` 的缓存组 |
| `GET /_groupcache/userNames/user:99` | `500` | 缓存组存在，但 `Getter` 返回 `user not found` |

缓存未命中本身不会产生 HTTP 错误。只要 `Getter` 能取到数据，请求仍然成功。当前实现把 `Group.Get` 返回的所有错误都映射成 `500`，客户端看到 `cache lookup failed`，具体原因留在服务端日志里。

## 与原版 groupcache 的区别

[原版 `HTTPPool`](https://github.com/golang/groupcache/blob/2c02b8208cf8c02a3e358cb1d9b60950647543fc/http.go#L38-L59) 还保存节点地址和一致性哈希表，用于选择负责某个键的节点。当前服务只查本机的 `Group`，因此不需要这些字段。

[原版 `ServeHTTP`](https://github.com/golang/groupcache/blob/2c02b8208cf8c02a3e358cb1d9b60950647543fc/http.go#L142-L184) 会把查询结果编码成 Protobuf 消息。当前服务直接返回缓存值的原始字节，所以客户端可以直接读到 `Tom`。
