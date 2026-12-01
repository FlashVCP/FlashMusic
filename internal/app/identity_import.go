package app

import (
	"bytes"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/draw"
	_ "image/jpeg"
	_ "image/png"
	"net/url"
	"strings"

	"github.com/makiuchi-d/gozxing"
	"github.com/makiuchi-d/gozxing/qrcode"

	"netease-music-mygo/internal/vcp/identity"
)

const identityCardCompactPassword = "FlashVcpCardKey2026"

// parseIdentityPayload 解析 77 字节压缩身份卡 Base64、FVCP-ID1:、JSON/URL 载荷、12 词助记词或 64 位 Hex 私钥。
func parseIdentityPayload(input string) (*identity.Identity, error) {
	clean := strings.TrimSpace(input)
	if clean == "" {
		return nil, errors.New("内容为空")
	}

	// 兼容 JSON 封装二维码 (如手机端导出的 {"type":"sovereign_identity","compactCard":"..."})
	if strings.HasPrefix(clean, "{") {
		var obj map[string]any
		if json.Unmarshal([]byte(clean), &obj) == nil {
			for _, key := range []string{"compactCard", "card", "payload", "mnemonic", "privateKey", "privKey"} {
				if v, ok := obj[key].(string); ok && strings.TrimSpace(v) != "" {
					if imp, err := parseIdentityPayload(v); err == nil && imp != nil {
						return imp, nil
					}
				}
			}
		}
	}

	// 兼容 URL / DeepLink 封装 (如 flashmusic://identity/xxx 或 flashvcp://...?card=xxx)
	for _, prefix := range []string{"flashmusic://identity/", "flashmusic:", "flashvcp://identity/", "FVCP-ID1:"} {
		if strings.HasPrefix(clean, prefix) {
			clean = strings.TrimSpace(strings.TrimPrefix(clean, prefix))
			break
		}
	}
	if strings.Contains(clean, "://") {
		if u, err := url.Parse(clean); err == nil {
			for _, key := range []string{"card", "compactCard", "payload", "mnemonic", "id"} {
				if v := strings.TrimSpace(u.Query().Get(key)); v != "" {
					if imp, err := parseIdentityPayload(v); err == nil && imp != nil {
						return imp, nil
					}
				}
			}
		}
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
// 1) 身份卡 PNG（内嵌 tEXt 水印）；2) 任意包含身份二维码的截图/卡片图/照片。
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

	text, err := decodeQRFromImage(img)
	if err != nil {
		return nil, errors.New("未在图片中识别到二维码")
	}
	imp, err := parseIdentityPayload(text)
	if err != nil {
		return nil, errors.New("不是有效的 FlashVCP 身份二维码")
	}
	return imp, nil
}

func decodeQRFromImage(img image.Image) (string, error) {
	reader := qrcode.NewQRCodeReader()
	hints := map[gozxing.DecodeHintType]interface{}{
		gozxing.DecodeHintType_TRY_HARDER: true,
	}

	tryDecodeSingle := func(candidate image.Image) (string, bool) {
		src := gozxing.NewLuminanceSourceFromImage(candidate)
		sources := []gozxing.LuminanceSource{src, src.Invert()}
		for _, s := range sources {
			for _, binarizer := range []gozxing.Binarizer{
				gozxing.NewHybridBinarizer(s),
				gozxing.NewGlobalHistgramBinarizer(s),
			} {
				if bmp, err := gozxing.NewBinaryBitmap(binarizer); err == nil {
					if res, err := reader.Decode(bmp, hints); err == nil && res != nil {
						return res.GetText(), true
					}
				}
			}
		}
		return "", false
	}

	// 1. 原图直接尝试（含补白边）
	if text, ok := tryDecodeSingle(img); ok {
		return text, nil
	}
	if text, ok := tryDecodeSingle(padWhiteQuietZone(img, 24)); ok {
		return text, nil
	}

	// 2. 高分辨率图片降采样尝试 (适配手机保存大图与 Retina 截图)
	b := img.Bounds()
	maxDim := max(b.Dx(), b.Dy())
	for _, targetMax := range []int{900, 600} {
		if maxDim > targetMax+80 {
			scaled := resizeImageNearest(img, targetMax)
			if text, ok := tryDecodeSingle(scaled); ok {
				return text, nil
			}
			if text, ok := tryDecodeSingle(padWhiteQuietZone(scaled, 20)); ok {
				return text, nil
			}
		}
	}

	// 3. 常见卡片/截图区域裁剪尝试（居中 72%、下半区 68%、上半区 68%），并补白边防紧贴裁剪失败
	crops := []image.Rectangle{
		rectRatio(b, 0.14, 0.14, 0.86, 0.86), // 中心区域
		rectRatio(b, 0.08, 0.28, 0.92, 0.94), // 偏中下区域（带标题卡片常见位置）
		rectRatio(b, 0.08, 0.06, 0.92, 0.72), // 偏中上区域
	}
	for _, cr := range crops {
		cropped := cropImage(img, cr)
		if cropped == nil {
			continue
		}
		if text, ok := tryDecodeSingle(padWhiteQuietZone(cropped, 24)); ok {
			return text, nil
		}
		if max(cropped.Bounds().Dx(), cropped.Bounds().Dy()) > 800 {
			if text, ok := tryDecodeSingle(padWhiteQuietZone(resizeImageNearest(cropped, 640), 20)); ok {
				return text, nil
			}
		}
	}

	return "", errors.New("未在图片中识别到二维码")
}

func padWhiteQuietZone(img image.Image, pad int) image.Image {
	b := img.Bounds()
	dst := image.NewRGBA(image.Rect(0, 0, b.Dx()+pad*2, b.Dy()+pad*2))
	draw.Draw(dst, dst.Bounds(), &image.Uniform{C: color.White}, image.Point{}, draw.Src)
	draw.Draw(dst, image.Rect(pad, pad, pad+b.Dx(), pad+b.Dy()), img, b.Min, draw.Over)
	return dst
}

func resizeImageNearest(img image.Image, targetMax int) image.Image {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return img
	}
	var nw, nh int
	if w >= h {
		nw = targetMax
		nh = max(1, h*targetMax/w)
	} else {
		nh = targetMax
		nw = max(1, w*targetMax/h)
	}
	dst := image.NewRGBA(image.Rect(0, 0, nw, nh))
	for y := 0; y < nh; y++ {
		sy := b.Min.Y + y*h/nh
		for x := 0; x < nw; x++ {
			sx := b.Min.X + x*w/nw
			dst.Set(x, y, img.At(sx, sy))
		}
	}
	return dst
}

func rectRatio(b image.Rectangle, x0, y0, x1, y1 float64) image.Rectangle {
	w, h := float64(b.Dx()), float64(b.Dy())
	return image.Rect(
		b.Min.X+int(w*x0),
		b.Min.Y+int(h*y0),
		b.Min.X+int(w*x1),
		b.Min.Y+int(h*y1),
	).Intersect(b)
}

func cropImage(img image.Image, r image.Rectangle) image.Image {
	if r.Empty() || r.Dx() < 32 || r.Dy() < 32 {
		return nil
	}
	dst := image.NewRGBA(image.Rect(0, 0, r.Dx(), r.Dy()))
	draw.Draw(dst, dst.Bounds(), &image.Uniform{C: color.White}, image.Point{}, draw.Src)
	draw.Draw(dst, dst.Bounds(), img, r.Min, draw.Over)
	return dst
}
