package main

import (
	"log"
	"os"

	"netease-music-mygo/internal/app"
	"netease-music-mygo/internal/vcp"
)

func main() {
	if len(os.Args) == 2 && os.Args[1] == "--node-center" {
		if err := app.RunNodeCenter(); err != nil {
			log.Fatal(err)
		}
		return
	}
	// 启用 Windows 系统的 HEVC (H.265) 硬件解码扩展与媒体无手势自动起播
	if os.Getenv("WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS") == "" {
		os.Setenv("WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS", "--enable-features=PlatformHEVCDecoderSupport --autoplay-policy=no-user-gesture-required")
	}

	// 启动方案 A 客户端原生回环流服务与动态规则管理器（内含全局唯一一次启动设备注册检查）
	vcp.GetLocalStreamServer()
	vcp.GetRuleManager()

	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}
