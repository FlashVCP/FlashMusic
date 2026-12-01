package app

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"testing"

	"rsc.io/qr"

	"netease-music-mygo/internal/vcp/identity"
)

func TestImportIdentityFromQRImage(t *testing.T) {
	id, err := identity.CreateNewIdentity()
	if err != nil {
		t.Fatal(err)
	}
	compact, err := id.ExportCompactBase64(identityCardCompactPassword)
	if err != nil {
		t.Fatal(err)
	}
	code, err := qr.Encode(compact, qr.M)
	if err != nil {
		t.Fatal(err)
	}
	// rsc.io/qr 的 PNG 已含 quiet zone 之外的模块，放大后解码
	got, err := importIdentityFromImageBytes(code.PNG())
	if err != nil {
		t.Fatalf("QR 图片导入失败: %v", err)
	}
	if got.Address != id.Address {
		t.Fatalf("地址不一致: %s vs %s", got.Address, id.Address)
	}
	_ = png.Decode
	_ = bytes.NewReader
}

func TestImportIdentityFromCardPNG(t *testing.T) {
	id, err := identity.CreateNewIdentity()
	if err != nil {
		t.Fatal(err)
	}
	card, err := identity.RenderIdentityCard(id, identityCardCompactPassword)
	if err != nil {
		t.Fatal(err)
	}
	got, err := importIdentityFromImageBytes(card)
	if err != nil {
		t.Fatalf("身份卡 PNG 导入失败: %v", err)
	}
	if got.Address != id.Address {
		t.Fatalf("地址不一致")
	}
}

func TestParseIdentityPayloadMnemonic(t *testing.T) {
	id, _ := identity.CreateNewIdentity()
	got, err := parseIdentityPayload("FVCP-ID1:" + id.Mnemonic)
	if err != nil || got.Address != id.Address {
		t.Fatalf("助记词解析失败: %v", err)
	}
}

func TestImportIdentityFromHighResDarkCardScreenshot(t *testing.T) {
	id, err := identity.CreateNewIdentity()
	if err != nil {
		t.Fatal(err)
	}
	compact, err := id.ExportCompactBase64(identityCardCompactPassword)
	if err != nil {
		t.Fatal(err)
	}
	code, err := qr.Encode(compact, qr.M)
	if err != nil {
		t.Fatal(err)
	}
	qrImg, _, err := image.Decode(bytes.NewReader(code.PNG()))
	if err != nil {
		t.Fatal(err)
	}

	// 模拟 1080x1920 手机暗色背景身份卡截图，二维码位于偏下中心（仅约 320x320）且 JSON 封装测试
	canvas := image.NewRGBA(image.Rect(0, 0, 1080, 1920))
	draw.Draw(canvas, canvas.Bounds(), &image.Uniform{C: color.RGBA{18, 22, 32, 255}}, image.Point{}, draw.Src)
	// 绘制居中白色卡片框 (380x380) + 放大二维码
	cardBox := image.Rect(350, 780, 730, 1160)
	draw.Draw(canvas, cardBox, &image.Uniform{C: color.White}, image.Point{}, draw.Src)
	scaledQR := resizeImageNearest(qrImg, 320)
	draw.Draw(canvas, image.Rect(380, 810, 700, 1130), scaledQR, scaledQR.Bounds().Min, draw.Over)

	var buf bytes.Buffer
	if err := png.Encode(&buf, canvas); err != nil {
		t.Fatal(err)
	}

	got, err := importIdentityFromImageBytes(buf.Bytes())
	if err != nil {
		t.Fatalf("高清暗色卡片截图二维码识别失败: %v", err)
	}
	if got.Address != id.Address {
		t.Fatalf("地址不一致: %s vs %s", got.Address, id.Address)
	}

	// 顺便验证 JSON 封装载荷解析
	gotJSON, err := parseIdentityPayload(`{"type":"sovereign_identity","compactCard":"` + compact + `"}`)
	if err != nil || gotJSON.Address != id.Address {
		t.Fatalf("JSON 载荷解析失败: %v", err)
	}
}
