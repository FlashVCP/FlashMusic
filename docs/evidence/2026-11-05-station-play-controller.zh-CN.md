# 原剧场播放按钮与游客准备控制器

## 本批实际交付

原 Station 剧场控制栏和舞台播放按钮调用 `startStationPlayback`。只有用户明确选择实际返回的字符串 episode ID 并点击播放，才创建游客会话并请求已有 `RequestGuestPreparation`。浏览、搜索、导入、显示目录和选择剧集不触发准备。

- 复用当前 StationAdapter 的固定 HTTPS API trust：`https://open.flashvcp.org`，拒重定向；媒体入口仍是 `https://origin.flashvcp.org`。
- 游客凭证只保存在内存。后续重试先 Resolve 原游客，再复用相同动作号；网络失败不改原动作、不自动换身份。
- 同时只运行一个准备请求。选集、切剧、返回目录、目录刷新或导航离开都会取消/增加 generation；旧响应不能改变当前 UI。
- 只接受本集精确 operator/drama/episode/episodeNumber/codec、preparing、preparationAuthorized=true、playbackEnabled=false 结果。
- 准备结果不启动 WebView、不生成 session/key、不打开媒体 URL、不写播放历史。
- 原生界面结构、配色、画幅/双栏控制和选集布局没有改变。
- H264 为保守能力选择，未基于 UA/自报启用 HEVC。
- 本地取消请求不是服务端 detach 回执；尚未接通服务器释放 API，不能宣称共享任务引用已释放。

## 测试与审查

- 新控制器测试先因缺少控制器/状态编译失败；实现后通过。这是缺少功能的初始 RED，不是完整产品行为 RED。
- 两个真实 UI 按钮、重复点击、重试稳定动作、切集/返回、错/拒绝结果、未选集不派单测试通过。
- 导航取消行为先失败：leaving Station retained preparation request；修复后 GREEN。
- 独立审查发现临时 guest Resolve 失败会丢弃原凭证/动作号。补 response-lost→Resolve outage→recovery 行为测试，先 RED 后 GREEN；恢复后保持同 token/action，失败校验期间零派单。定向复审确认 Important 已解决，无新 Critical/Important。
- `TestStationPlaybackHTTPAdapter` 用受控 HTTP transport 执行真实 StationAdapter/JSON/header/状态校验，通过 UI 点击观察创建/验证游客和 preparation-intent 请求。不是对部署服务的真实网络联验，不代表后端路由已挂载。
- `go test -p 2 ./internal/app ./internal/vcp -run Station -count=5 -timeout=120s` PASS；新增 UI 测试 count=5 PASS。
- 完整 `go build -p 2 ./...` 和 `go vet -p 2 ./...` PASS。未执行 mygo 打包或安装。
- `go test -p 2 ./internal/... -timeout=120s` FAIL：既有 TestAccountMenu、TestAccountMenuOpensOwnPage、TestSearchKinds、TestSearchHistoryChoice、TestSuggestionOpensPage、TestPodcastsTabLoads、TestNotchGreetsOnce、TestNotchGreetingKeptUnderPointer、TestLastStretch、TestAddSongToPlaylist、TestRemoveSongFromPlaylist；TestCreatePlaylist 导致 2 分钟超时。与前轮记录的 UI 基线一致，不声称整仓全绿。

## 还未完成前端播放

后端 preparation response 仍明确 `playbackEnabled=false`。真实 Cloud session/material provider、signed media lease/容量预算、正式 map 发行绑定、浏览器身份与设备密钥交接及可信 HTTPS player document 尚未组装，所以这批不能宣称首帧、连续播放、拖动、倍速或自动下一集通过。

VCP 侧共享 parser、正式 map index、父密文重组器和安全 hls.js loader 均已合入，不另写一套、不恢复旧 `/player/embed?src=...` 或 127.0.0.1:8901 客户端回退。

原 FlashMusic 主工作区 `scripts/build-windows.bat` 未修改。未部署、未安装、未改 DNS/WAF、未轮换密钥、未开启正式播放门禁。
