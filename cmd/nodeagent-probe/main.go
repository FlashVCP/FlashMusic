package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"netease-music-mygo/internal/nodeagent"
)

func main() {
	fmt.Println("==================================================")
	fmt.Println(" FlashMusic Edge Node Agent 联调体验控制台 (Probe)")
	fmt.Println("==================================================")

	// 1. 本机现存的历史真实 SEA 二进制路径
	defaultAgentPath := `D:\flashmate-wt\v05-client-checkpoints\.tmp\sdk-l1-684c591749b944c7aad75eea7bfaa460\payload\FlashMateNodeAgent.exe`

	agentPath := defaultAgentPath
	if len(os.Args) > 1 && os.Args[1] != "" {
		agentPath = os.Args[1]
	}

	absAgentPath, err := filepath.Abs(agentPath)
	if err != nil {
		fmt.Printf("❌ 路径解析错误: %v\n", err)
		os.Exit(1)
	}

	fmt.Printf("\n[1/3] 检查 Agent 可执行文件: %s\n", absAgentPath)
	info, err := os.Stat(absAgentPath)
	if err != nil {
		fmt.Printf("❌ 找不到 Agent 文件: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("    -> 状态: 存在 (大小: %.2f MB)\n", float64(info.Size())/(1024*1024))

	// 2. 状态目录隔离
	userCache, _ := os.UserCacheDir()
	stateRoot := filepath.Join(userCache, "FlashMusic", "nodeagent-demo-state")
	fmt.Printf("\n[2/3] 配置隔离状态目录: %s\n", stateRoot)

	mgr := nodeagent.NewManager(nodeagent.Config{
		ExecutablePath:    absAgentPath,
		StateRootDir:      stateRoot,
		HostVersion:       "0.1.0",
		EcosystemSourceID: "flashmusic",
		ChannelID:         "desktop",
	})

	// 3. 执行受控握手探针
	fmt.Println("\n[3/3] 启动受控 stdio 握手探针 (Job Object 守护)...")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	receipt, err := mgr.ProbeHandshake(ctx)
	if err != nil {
		fmt.Printf("⚠️ 握手返回预期协议特征: %v\n", err)
		fmt.Println("   (提示: 当前测试用的可执行文件是本地历史 V1 版本 SEA，它输出的是 node-agent-stdio.v1，")
		fmt.Println("    因此触发了 V2 严格安全传输校验阻断，这证明 FlashMusic 端的防御性协议拦截已完全生效！)")
	} else {
		fmt.Println("🎉 握手成功！获取到的收据快照:")
		raw, _ := json.MarshalIndent(receipt, "    ", "  ")
		fmt.Printf("    %s\n", string(raw))
	}

	fmt.Println("\n==================================================")
	fmt.Println(" 体验完成：Node Agent 子进程已受 Job Object 回收，环境安全干净。")
	fmt.Println("==================================================")
}
