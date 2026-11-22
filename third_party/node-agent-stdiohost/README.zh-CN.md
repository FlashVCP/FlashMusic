# Go stdio Host（FlashMusic 接入样板）

这个包是 FlashMusic 等 Go 宿主拉起 `FlashMateNodeAgent.exe` 的最小语言无关接缝。它只实现 `node-agent-stdio.v2` 的进程和帧管理：

1. 用 `--host-transport=stdio` 拉起 Agent；
2. 等待唯一 `ready` 帧；
3. 发送 `initialize-bound`；
4. 如果 bound 初始化已经返回 `CONNECTED`，直接收口；只有兼容旧 Agent 时才发送一次 `connect`；
5. 等待 Agent 内部完成 `challenge → attest → hello → heartbeat`，并从 `CONNECTED` reply 收口；
6. 关闭 stdin，等待 Agent 正常退出。

正式的 bound 启动路径由 `initialize-bound` 原子完成 Cloud 会话连接，因此 Go 宿主不会重复发送 `connect`。`HandshakeReceipt.connectedVia` 会记录实际收口路径（`initialize-bound` 或兼容性的 `connect`）。

Go 不读取或生成设备私钥，不拼 Cloud 签名，也不持有 Portal token。节点身份、Cloud session 和四步签名握手仍由 Node Agent 负责。`Run` 只接受绝对路径和受约束的 `HostContext`，帧上限固定为 1 MiB，业务协议版本固定为 `node-agent.v2`，传输版本固定为 `node-agent-stdio.v2`。

当前模块没有第三方依赖。真实 SEA/Cloud 回归由上层受管 runner 提供 Agent 可执行文件、隔离 root 和本地 Cloud fixture；本模块的单测只覆盖进程/帧接缝，不把 fixture 结果冒充公网或生产证据。
