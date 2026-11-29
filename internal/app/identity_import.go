package app

import (
	"bytes"
	"errors"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"strings"

	"github.com/makiuchi-d/gozxing"
	"github.com/makiuchi-d/gozxing/qrcode"

	"netease-music-mygo/internal/vcp/identity"
)

const identityCardCompactPassword = "FlashVcpCardKey2026"

// parseIdentityPayload 解析 77 字节压缩身份卡 Base64、FVCP-ID1:、12 词助记词或 64 位 Hex 私钥。
func parseIdentityPayload(input string) (*identity.Identity, error) {
	clean := strings.TrimSpace(input)
	clean = strings.TrimSpace(strings.TrimPrefix(clean, "FVCP-ID1:"))
	if clean == "" {
		return nil, errors.New("内容为空")
	}
	if imp, err := identity.ImportFromCompactBase64(clean, identityCardCompactPassword); err == nil && imp != nil {
		return imp, nil
	}
	if len(strings.Fields(clean)) == 1 {
		return identity.ImportFromPrivateKeyHex(clean)
	}
	return identity.ImportFromMnemonic(clean, "")
}

// importIdentityFromImageBytes 支持两类图片：
// 1) 身份卡 PNG（内嵌 tEXt 水印）；2) 任意包含身份二维码的截图/照片。
func importIdentityFromImageBytes(raw []byte) (*identity.Identity, error) {
	if payload, err := identity.ParseIdentityCard(raw); err == nil && payload != "" {
		if imp, impErr := identity.ImportFromCompactBase64(payload, identityCardCompactPassword); impErr == nil && imp != nil {
			return imp, nil
		}
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, errors.New("无法读取图片，请选择 PNG/JPG 文件")
	}
	bmp, err := gozxing.NewBinaryBitmapFromImage(img)
	if err != nil {
		return nil, errors.New("图片处理失败")
	}
	result, err := qrcode.NewQRCodeReader().Decode(bmp, map[gozxing.DecodeHintType]interface{}{
		gozxing.DecodeHintType_TRY_HARDER: true,
	})
	if err != nil {
		return nil, errors.New("未在图片中识别到二维码")
	}
	imp, err := parseIdentityPayload(result.GetText())
	if err != nil {
		return nil, errors.New("不是有效的 FlashVCP 身份二维码")
	}
	return imp, nil
}
