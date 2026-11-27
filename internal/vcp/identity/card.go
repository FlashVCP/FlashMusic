package identity

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"os"
	"strings"
	"time"

	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/gofont/gomono"
	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
	"rsc.io/qr"
)

const (
	CardWidth  = 860
	CardHeight = 540

	pngMetadataKey = "flashmusic_identity"
)

// GenerateQRCodePNG creates a Level H (highest error correction) QR code PNG from a compact Base64 payload.
func GenerateQRCodePNG(compactBase64 string) ([]byte, error) {
	code, err := qr.Encode(compactBase64, qr.H)
	if err != nil {
		return nil, fmt.Errorf("failed to encode QR: %w", err)
	}
	return code.PNG(), nil
}

// RenderIdentityCard generates a complete high-fidelity PNG Identity Card (Paper Wallet) in Apple Card clean light theme.
// It embeds the encrypted keystore both visually as a Level-H QR code and inside the PNG metadata chunk for 100% reliable import.
func RenderIdentityCard(id *Identity, password string) ([]byte, error) {
	if id == nil {
		return nil, errors.New("identity is nil")
	}

	compactB64, err := id.ExportCompactBase64(password)
	if err != nil {
		return nil, err
	}

	qrPngBytes, err := GenerateQRCodePNG(compactB64)
	if err != nil {
		return nil, err
	}

	qrImg, err := png.Decode(bytes.NewReader(qrPngBytes))
	if err != nil {
		return nil, fmt.Errorf("decode QR failed: %w", err)
	}

	canvas := image.NewRGBA(image.Rect(0, 0, CardWidth, CardHeight))

	// 1. 纯净优雅亮色底板渐变 (纯白至微奶白 / 钛银质感: #ffffff -> #f8fafc -> #f1f5f9)
	for y := 0; y < CardHeight; y++ {
		t := float64(y) / float64(CardHeight)
		r := uint8(255 - t*8)
		g := uint8(255 - t*6)
		b := uint8(255 - t*4)
		for x := 0; x < CardWidth; x++ {
			canvas.SetRGBA(x, y, color.RGBA{R: r, G: g, B: b, A: 255})
		}
	}

	// 2. 细微科技防伪浅色网格 (极淡的灰银色)
	for y := 0; y < CardHeight; y++ {
		for x := 0; x < CardWidth; x++ {
			if (x+y)%28 == 0 || (x-y+1000)%28 == 0 {
				c := canvas.RGBAAt(x, y)
				canvas.SetRGBA(x, y, color.RGBA{
					R: sub255(int(c.R) - 6),
					G: sub255(int(c.G) - 6),
					B: sub255(int(c.B) - 6),
					A: 255,
				})
			}
		}
	}

	// 3. 卡片外层双层高雅银灰/钛金微边框
	borderOuter := color.RGBA{R: 203, G: 213, B: 225, A: 255} // Slate-300
	borderInner := color.RGBA{R: 226, G: 232, B: 240, A: 255} // Slate-200
	drawRoundedRectBorder(canvas, 16, 16, CardWidth-16, CardHeight-16, 20, borderOuter, 1)
	drawRoundedRectBorder(canvas, 19, 19, CardWidth-19, CardHeight-19, 18, borderInner, 1)

	// 顶部香槟金流光微边 (高雅点缀)
	for x := 80; x < CardWidth-80; x++ {
		ratio := 1.0 - math.Abs(float64(x-CardWidth/2))/float64(CardWidth/2)
		alpha := uint8(ratio * 220)
		canvas.SetRGBA(x, 18, color.RGBA{R: 217, G: 119, B: 6, A: alpha})
	}

	// 4. 左侧二维码卡槽 (高纯度雪白卡槽 + 柔和细边框 + 微内阴影)
	qrSize := 216
	plateX := 48
	plateY := 72
	plateW := qrSize + 32
	plateH := qrSize + 32
	fillRoundedRect(canvas, plateX, plateY, plateX+plateW, plateY+plateH, 14, color.White)
	drawRoundedRectBorder(canvas, plateX, plateY, plateX+plateW, plateY+plateH, 14, color.RGBA{203, 213, 225, 255}, 1)
	drawRoundedRectBorder(canvas, plateX+1, plateY+1, plateX+plateW-1, plateY+plateH-1, 13, color.RGBA{241, 245, 249, 255}, 1)

	// 绘制二维码
	scaleNearest(canvas, image.Rect(plateX+16, plateY+16, plateX+16+qrSize, plateY+16+qrSize), qrImg)

	// 二维码中心嵌入高辨识度徽标 (28x28 雪白圆角底座 + 翡翠绿盾牌)
	emblemX := plateX + 16 + qrSize/2 - 14
	emblemY := plateY + 16 + qrSize/2 - 14
	fillRoundedRect(canvas, emblemX, emblemY, emblemX+28, emblemY+28, 6, color.White)
	drawRoundedRectBorder(canvas, emblemX, emblemY, emblemX+28, emblemY+28, 6, color.RGBA{16, 185, 129, 255}, 1)
	drawMiniShield(canvas, emblemX+6, emblemY+5, color.RGBA{16, 185, 129, 255})

	// 5. 字体渲染系统
	regularFont, _ := opentype.Parse(goregular.TTF)
	boldFont, _ := opentype.Parse(gobold.TTF)
	monoFont, _ := opentype.Parse(gomono.TTF)

	var cnFont *opentype.Font
	if msyhBytes, err := os.ReadFile("C:\\Windows\\Fonts\\msyh.ttc"); err == nil {
		if collection, err := opentype.ParseCollection(msyhBytes); err == nil && collection.NumFonts() > 0 {
			cnFont, _ = collection.Font(0)
		}
	}

	drawText := func(x, y int, text string, size float64, col color.Color, isBold, isMono bool) {
		f := regularFont
		if isBold {
			f = boldFont
		}
		if isMono {
			f = monoFont
		}
		if cnFont != nil && containsChinese(text) {
			f = cnFont
		}
		face, _ := opentype.NewFace(f, &opentype.FaceOptions{
			Size:    size,
			DPI:     72,
			Hinting: font.HintingFull,
		})
		drawer := font.Drawer{
			Dst:  canvas,
			Src:  image.NewUniform(col),
			Face: face,
			Dot:  fixed.Point26_6{X: fixed.I(x), Y: fixed.I(y)},
		}
		drawer.DrawString(text)
	}

	// 二维码下方辅助说明 (高级科技蓝灰)
	drawText(plateX+36, plateY+plateH+24, "[ SCAN TO IMPORT / 扫码导入 ]", 11.5, color.RGBA{2, 132, 199, 255}, true, false)
	drawText(plateX+22, plateY+plateH+42, "Level-H Error Correction · AES-256", 10.5, color.RGBA{100, 116, 139, 255}, false, false)

	// 6. 右侧区域内容绘制
	rightX := 336
	boxW := CardWidth - rightX - 48 // 476px

	// A. 顶部品牌与卡种标题 (石墨黑高对比排版)
	drawText(rightX, 72, "FLASHVCP DEPIN NETWORK", 11.5, color.RGBA{180, 83, 9, 255}, true, false) // 琥珀暗金
	drawText(rightX, 102, "SOVEREIGN IDENTITY CARD", 22, color.RGBA{15, 23, 42, 255}, true, false)  // Slate-900
	drawText(rightX, 126, "去中心化主权节点通行证 · 免密验签凭据", 12.5, color.RGBA{71, 85, 105, 255}, false, false)

	// 右上角智能金色芯片 (Smart Chip 46x34 在亮底上尤为醒目)
	chipX := CardWidth - 106
	chipY := 68
	drawSmartChip(canvas, chipX, chipY)

	// Web3 状态徽章 (极简柔和绿底 + 翠绿微标)
	badgeX := rightX
	badgeY := 142
	fillRoundedRect(canvas, badgeX, badgeY, badgeX+142, badgeY+22, 11, color.RGBA{236, 253, 245, 255})
	drawRoundedRectBorder(canvas, badgeX, badgeY, badgeX+142, badgeY+22, 11, color.RGBA{52, 211, 153, 255}, 1)
	fillCircle(canvas, badgeX+13, badgeY+11, 4, color.RGBA{16, 185, 129, 255})
	drawText(badgeX+25, badgeY+15, "SECURED & ACTIVE", 9.5, color.RGBA{5, 150, 105, 255}, true, false)

	// B. 核心公钥地址控制台卡槽 (极简亮灰底 + 纯黑等宽文字)
	boxY := 182
	boxH := 104
	fillRoundedRect(canvas, rightX, boxY, rightX+boxW, boxY+boxH, 12, color.RGBA{248, 250, 252, 255})
	drawRoundedRectBorder(canvas, rightX, boxY, rightX+boxW, boxY+boxH, 12, color.RGBA{203, 213, 225, 255}, 1)

	drawText(rightX+18, boxY+28, "NODE PUBLIC ADDRESS / 专属节点公钥地址 (Ethereum-Compatible)", 10.5, color.RGBA{100, 116, 139, 255}, false, false)
	drawText(rightX+18, boxY+58, id.Address, 14.5, color.RGBA{15, 23, 42, 255}, true, true)
	drawText(rightX+18, boxY+84, "Key Algorithm: secp256k1 · Curve: Koblitz · Non-Custodial", 10.5, color.RGBA{2, 132, 199, 255}, false, false)

	// C. 双栏参数规格区 (Specifications)
	specY := 304
	specH := 76
	fillRoundedRect(canvas, rightX, specY, rightX+boxW, specY+specH, 10, color.RGBA{248, 250, 252, 255})
	drawRoundedRectBorder(canvas, rightX, specY, rightX+boxW, specY+specH, 10, color.RGBA{226, 232, 240, 255}, 1)

	col1X := rightX + 18
	col2X := rightX + boxW/2 + 8
	labelCol := color.RGBA{120, 53, 15, 255} // Amber-900
	valCol := color.RGBA{30, 41, 59, 255}    // Slate-800

	drawText(col1X, specY+26, "STANDARD :", 10, labelCol, true, false)
	drawText(col1X+72, specY+26, "EIP-191 / BIP-39", 10, valCol, false, true)

	drawText(col1X, specY+52, "WORKLOAD :", 10, labelCol, true, false)
	drawText(col1X+72, specY+52, "MEDIA_SEGMENT_CACHE", 10, valCol, false, true)

	drawText(col2X, specY+26, "SECURITY :", 10, labelCol, true, false)
	drawText(col2X+68, specY+26, "Scrypt + AES-256-GCM", 10, valCol, false, true)

	drawText(col2X, specY+52, "NETWORK  :", 10, labelCol, true, false)
	drawText(col2X+68, specY+52, "FlashVCP DePIN Edge", 10, valCol, false, true)

	// D. 底部金融级安全警示条 (大厂标准：温和浅琥珀色底 + 规范双行留白防溢出)
	warnY := 396
	warnH := 76
	fillRoundedRect(canvas, rightX, warnY, rightX+boxW, warnY+warnH, 10, color.RGBA{254, 242, 242, 255}) // 浅暖粉白
	drawRoundedRectBorder(canvas, rightX, warnY, rightX+boxW, warnY+warnH, 10, color.RGBA{248, 113, 113, 255}, 1) // 浅红边框

	// 原生矢量黄色三角警示标
	drawWarningTriangle(canvas, rightX+16, warnY+13)

	drawText(rightX+38, warnY+25, "SECURITY EMERGENCY NOTICE / 安全保密守则", 10.5, color.RGBA{185, 28, 28, 255}, true, false)
	drawText(rightX+16, warnY+46, "• 本卡内嵌高密离线加密私钥，仅用于本机免密验签与清算。", 9.5, color.RGBA{127, 29, 29, 255}, false, false)
	drawText(rightX+16, warnY+64, "• 请务必离线妥善保管，严禁分享他人、截图泄露或上传至公开网络！", 9.5, color.RGBA{127, 29, 29, 255}, false, false)

	// 7. 编码为 PNG
	var buf bytes.Buffer
	if err := png.Encode(&buf, canvas); err != nil {
		return nil, fmt.Errorf("encode PNG failed: %w", err)
	}

	// 8. 注入 PNG tEXt 元数据块 (提供 100% 拖拽极速解析)
	pngWithMeta, err := injectPNGTextChunk(buf.Bytes(), pngMetadataKey, compactB64)
	if err != nil {
		return buf.Bytes(), nil
	}
	return pngWithMeta, nil
}

// ParseIdentityCard extracts the compact Base64 payload from a PNG image file, file path, or direct Base64 string.
func ParseIdentityCard(input []byte) (string, error) {
	if len(input) > 10*1024*1024 {
		return "", errors.New("输入文件超出大小限制 (最大 10MB)")
	}

	str := strings.TrimSpace(string(input))

	if len(str) < 512 && !strings.Contains(str, "\n") {
		cleanPath := strings.Trim(str, "\"'")
		if info, err := os.Stat(cleanPath); err == nil && !info.IsDir() {
			fileBytes, err := os.ReadFile(cleanPath)
			if err == nil {
				return ParseIdentityCard(fileBytes)
			}
		}
	}

	cleanB64 := strings.TrimPrefix(str, "flashmusic://identity/")
	cleanB64 = strings.TrimPrefix(cleanB64, "flashmusic:")

	if !strings.HasPrefix(cleanB64, "\x89PNG") && len(cleanB64) >= 100 && len(cleanB64) <= 120 {
		if _, err := DecodeBase64ToCompact(cleanB64); err == nil {
			return cleanB64, nil
		}
	}

	val, err := extractPNGTextChunk(input, pngMetadataKey)
	if err == nil && val != "" {
		if _, err := DecodeBase64ToCompact(val); err == nil {
			return val, nil
		}
	}

	return "", errors.New("未能从所选图片中识别出有效的 FlashMusic 节点身份卡数据，请确认文件完整性")
}

func sub255(v int) uint8 {
	if v < 0 {
		return 0
	}
	return uint8(v)
}

func containsChinese(s string) bool {
	for _, r := range s {
		if r >= 0x4e00 && r <= 0x9fff {
			return true
		}
	}
	return false
}

// scaleNearest 缩放图像
func scaleNearest(dst draw.Image, r image.Rectangle, src image.Image) {
	srcB := src.Bounds()
	sw, sh := srcB.Dx(), srcB.Dy()
	dw, dh := r.Dx(), r.Dy()
	if sw == 0 || sh == 0 || dw == 0 || dh == 0 {
		return
	}
	for y := 0; y < dh; y++ {
		sy := srcB.Min.Y + (y * sh / dh)
		for x := 0; x < dw; x++ {
			sx := srcB.Min.X + (x * sw / dw)
			dst.Set(r.Min.X+x, r.Min.Y+y, src.At(sx, sy))
		}
	}
}

// fillRoundedRect 绘制带圆角的纯色矩形
func fillRoundedRect(dst draw.Image, x0, y0, x1, y1, r int, col color.Color) {
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			dx := 0
			if x < x0+r {
				dx = (x0 + r) - x
			} else if x > x1-r-1 {
				dx = x - (x1 - r - 1)
			}
			dy := 0
			if y < y0+r {
				dy = (y0 + r) - y
			} else if y > y1-r-1 {
				dy = y - (y1 - r - 1)
			}
			if dx*dx+dy*dy <= r*r {
				dst.Set(x, y, col)
			}
		}
	}
}

// drawRoundedRectBorder 绘制圆角矩形边框
func drawRoundedRectBorder(dst draw.Image, x0, y0, x1, y1, r int, col color.Color, stroke int) {
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			dx := 0
			if x < x0+r {
				dx = (x0 + r) - x
			} else if x > x1-r-1 {
				dx = x - (x1 - r - 1)
			}
			dy := 0
			if y < y0+r {
				dy = (y0 + r) - y
			} else if y > y1-r-1 {
				dy = y - (y1 - r - 1)
			}
			distSq := dx*dx + dy*dy
			if distSq <= r*r {
				innerR := r - stroke
				if innerR <= 0 || distSq >= innerR*innerR || x < x0+stroke || x >= x1-stroke || y < y0+stroke || y >= y1-stroke {
					dst.Set(x, y, col)
				}
			}
		}
	}
}

// fillCircle 绘制实心圆
func fillCircle(dst draw.Image, cx, cy, r int, col color.Color) {
	for y := cy - r; y <= cy+r; y++ {
		for x := cx - r; x <= cx+r; x++ {
			if (x-cx)*(x-cx)+(y-cy)*(y-cy) <= r*r {
				dst.Set(x, y, col)
			}
		}
	}
}

// drawSmartChip 绘制高质感金色智能芯片图案 (46x34)
func drawSmartChip(dst draw.Image, x, y int) {
	goldBase := color.RGBA{R: 217, G: 119, B: 6, A: 255} // Amber-600
	goldDark := color.RGBA{R: 180, G: 83, B: 9, A: 255}  // Amber-700
	chipBg := color.RGBA{R: 251, G: 191, B: 36, A: 255}  // Amber-400

	fillRoundedRect(dst, x, y, x+46, y+34, 5, chipBg)
	drawRoundedRectBorder(dst, x, y, x+46, y+34, 5, goldBase, 1)

	for py := y + 4; py < y+30; py++ {
		dst.Set(x+16, py, goldDark)
		dst.Set(x+30, py, goldDark)
	}
	for px := x + 4; px < x+42; px++ {
		dst.Set(px, y+16, goldDark)
	}
}

// drawWarningTriangle 绘制矢量黄色三角警示图标 (16x15)
func drawWarningTriangle(dst draw.Image, x, y int) {
	yellow := color.RGBA{R: 245, G: 158, B: 11, A: 255} // Amber-500
	black := color.RGBA{R: 255, G: 255, B: 255, A: 255}

	for row := 0; row < 14; row++ {
		halfW := row * 8 / 13
		for col := -halfW; col <= halfW; col++ {
			dst.Set(x+7+col, y+row, yellow)
		}
	}
	for i := 3; i <= 8; i++ {
		dst.Set(x+7, y+i, black)
	}
	dst.Set(x+7, y+11, black)
}

// drawMiniShield 绘制中心盾牌微标 (16x16)
func drawMiniShield(dst draw.Image, x, y int, c color.Color) {
	for row := 0; row < 16; row++ {
		w := 7
		if row > 8 {
			w = 7 - (row - 8)
		}
		if w < 1 {
			w = 1
		}
		for dx := -w; dx <= w; dx++ {
			dst.Set(x+8+dx, y+row, c)
		}
	}
}

// injectPNGTextChunk inserts an ancillary tEXt chunk before IEND in a PNG stream.
func injectPNGTextChunk(pngBytes []byte, keyword, text string) ([]byte, error) {
	if len(pngBytes) < 8 || string(pngBytes[:8]) != "\x89PNG\r\n\x1a\n" {
		return nil, errors.New("not a valid PNG")
	}

	chunkData := append([]byte(keyword), 0x00)
	chunkData = append(chunkData, []byte(text)...)

	length := uint32(len(chunkData))
	chunkType := []byte("tEXt")

	crc := crc32.NewIEEE()
	crc.Write(chunkType)
	crc.Write(chunkData)
	crcVal := crc.Sum32()

	var chunk bytes.Buffer
	_ = binary.Write(&chunk, binary.BigEndian, length)
	chunk.Write(chunkType)
	chunk.Write(chunkData)
	_ = binary.Write(&chunk, binary.BigEndian, crcVal)

	iendIdx := bytes.LastIndex(pngBytes, []byte("IEND"))
	if iendIdx < 4 {
		return nil, errors.New("IEND chunk not found")
	}
	insertPos := iendIdx - 4

	res := make([]byte, 0, len(pngBytes)+chunk.Len())
	res = append(res, pngBytes[:insertPos]...)
	res = append(res, chunk.Bytes()...)
	res = append(res, pngBytes[insertPos:]...)

	return res, nil
}

// extractPNGTextChunk reads keyword value from PNG tEXt chunks.
func extractPNGTextChunk(pngBytes []byte, targetKey string) (string, error) {
	if len(pngBytes) < 8 || string(pngBytes[:8]) != "\x89PNG\r\n\x1a\n" {
		return "", errors.New("not a valid PNG")
	}

	offset := 8
	for offset+12 <= len(pngBytes) {
		length := binary.BigEndian.Uint32(pngBytes[offset : offset+4])
		chunkType := string(pngBytes[offset+4 : offset+8])
		dataStart := offset + 8
		dataEnd := dataStart + int(length)
		crcEnd := dataEnd + 4

		if crcEnd > len(pngBytes) {
			break
		}

		if chunkType == "tEXt" {
			chunkData := pngBytes[dataStart:dataEnd]
			nullIdx := bytes.IndexByte(chunkData, 0x00)
			if nullIdx > 0 {
				key := string(chunkData[:nullIdx])
				if key == targetKey {
					return string(chunkData[nullIdx+1:]), nil
				}
			}
		}

		if chunkType == "IEND" {
			break
		}

		offset = crcEnd
	}

	return "", errors.New("target chunk not found")
}

// FormatTimestamp returns a human readable timestamp for card issuance.
func FormatTimestamp(t time.Time) string {
	return t.Format("2006-01-02 15:04:05")
}
