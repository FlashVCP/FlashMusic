# FlashMusic 本地节点候选

常规构建不含节点 SDK，独立干净检出不需要该模块。要本机验证，使用 Windows x64、Go 1.27.3 与受管 Go SDK assemble 输出的原始 `module` 目录。只接受绑定 `291aefd9708c2d4f35f2c3b8af39a6bdc229cc2d`、manifest `85a27c575fa7555eeda39840242d58ad5f5fcf9f453bed68f6950c871ad10f0f` 的 L1 候选。模块的 `SOURCE-NOTICES.md` 声明 not-for-distribution，独立许可未定。**该模块和链接了它的应用程序仅供本地验证，不得发布或上传。**

在仓库根目录的临时 PowerShell 会话运行：

```powershell
$mod = & ./internal/nodesession/prepare-local-sdk.ps1 -Module <受管候选的完整module路径>
$env:GOWORK = 'off'
$env:GOFLAGS = "-tags=flashmusic_local_node `"-modfile=$mod`""
go test ./internal/nodesession
go tool mygo build -platform windows/amd64
```

脚本先核验每个运行时源文件、协议资产和上游通知的 SHA-256，只拷贝这些文件到 Git 忽略的 `.mygo/node-agent-local`；不拷贝测试 fixture、Agent、私钥或构建缓存。准备工作不访问网络；离线 Go 验证必须预置依赖缓存（包括 `regexp2 v1.11.0` 与 `jsonschema/v6 v6.0.3`，或使用受管候选的只读本地文件代理）。普通构建请在无上述环境变量的新会话执行。

`New(exe, root)` 接受发布目录内的 `FlashMateNodeAgent.exe` 和独立可写的状态目录，均需为绝对路径。SDK 强制核验原清单、Agent、LICENSE.txt 和 THIRD_PARTY_NOTICES.txt，且拒绝其他目录项。Agent 自行管理身份、设备签名和 Cloud 凭据；FlashMusic 不存储账户密码。Go 宿主为 flashmusic-desktop / flashmusic / desktop，默认申请 HOUSEHOLD / MEDIA_SEGMENT_CACHE，手动启动，20 Mbps，保活且电池供电时暂停，不自动恢复共享。

首次 Apply 执行本地预检、Portal 登录、身份注册和版本化提交。分片缓存申请会在提交前额外核对绑定的连通性证明。相同状态目录重试时优先使用 Agent 的既有绑定。Start 建立全新的设备控制连接并用设备身份重新读取审批、验证 Cloud 连通性证据和有效租约，以及 WAITING（待接单）或 RUNNING（执行中）状态；只有这两次运行态读取均成功时才显示共享。Close 会取消在途操作并有界回收进程。只读 Status 不访问网络；SHARING 期间定期读取 Agent 快照，遇失联或租约失效清空会话及租约。

在节点服务页或 `FlashMusic.exe --node-center` 选择“实时媒体”可申请 `HOUSEHOLD / MEDIA_LIVEKIT`。已有状态目录按云端申请的 `capabilities` 核对业务。实时媒体申请在本地预检与设备身份核验后提交。Cloud 接收申请后，管理员和绑定设备可继续完成媒体资格探测。“读取云端判定”通过绑定 Agent 显式请求 `ICE_P2P`，读取该业务的能力档案、原因码、证明 ID 和实际传输方式，随后关闭该次 Agent。能力判定有有效期。返回其他传输时显示实际值并报告不匹配。当前桌面构建缺少实时房间宿主，实时业务的共享按钮禁用。缓存业务继续使用原来的申请及启动流程。

该 SDK 的固定子进程环境不继承宿主的测试标志、PATH、代理或 TLS 覆盖。连接正式服务使用 Agent 自身受信任的配置；本地 Cloud 验证须使用 Agent 已支持的隔离状态目录及标准受管 TLS 配置，并取得真实 Cloud 审批、探测和租约。离线单测不证明公网、审批或收益。
