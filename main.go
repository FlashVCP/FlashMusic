package main

import (
	"log"
	"os"

	"netease-music-mygo/internal/app"
)

func main() {
	// 启用 Windows 系统的 HEVC (H.265) 硬件解码扩展与媒体无手势自动起播
	os.Setenv("WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS", "--enable-features=PlatformHEVCDecoderSupport --autoplay-policy=no-user-gesture-required")

	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}
