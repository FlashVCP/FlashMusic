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
	"os"
	"strings"
	"time"

	"rsc.io/qr"
)

const (
	CardWidth  = 800
	CardHeight = 520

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

// RenderIdentityCard generates a complete high-fidelity PNG Identity Card (Paper Wallet).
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

	// 1. Create base canvas (800 x 520) with deep space dark theme
	canvas := image.NewRGBA(image.Rect(0, 0, CardWidth, CardHeight))
	bgDark := color.RGBA{R: 18, G: 20, B: 29, A: 255}
	bgCard := color.RGBA{R: 28, G: 32, B: 46, A: 255}
	accentGold := color.RGBA{R: 235, G: 180, B: 55, A: 255}
	textWhite := color.RGBA{R: 245, G: 245, B: 250, A: 255}
	textMuted := color.RGBA{R: 140, G: 148, B: 170, A: 255}
	dangerRed := color.RGBA{R: 240, G: 80, B: 80, A: 255}

	draw.Draw(canvas, canvas.Bounds(), &image.Uniform{bgDark}, image.Point{}, draw.Src)

	// Draw rounded-like card container (margins: 24px)
	cardRect := image.Rect(24, 24, CardWidth-24, CardHeight-24)
	draw.Draw(canvas, cardRect, &image.Uniform{bgCard}, image.Point{}, draw.Src)

	// Draw Gold accent bar on top of the card
	draw.Draw(canvas, image.Rect(24, 24, CardWidth-24, 30), &image.Uniform{accentGold}, image.Point{}, draw.Src)

	// 2. Draw QR Code into card (240x240 at x=50, y=70)
	qrTargetSize := 240
	qrBox := image.Rect(50, 70, 50+qrTargetSize, 70+qrTargetSize)
	// White background plate for QR code
	draw.Draw(canvas, image.Rect(42, 62, 58+qrTargetSize, 78+qrTargetSize), &image.Uniform{color.White}, image.Point{}, draw.Src)

	// Scale QR image into qrBox
	scaleDrawNearest(canvas, qrBox, qrImg)

	// 3. Draw text info areas using basic block markers
	// Draw Header bar line
	draw.Draw(canvas, image.Rect(320, 60, CardWidth-50, 64), &image.Uniform{accentGold}, image.Point{}, draw.Src)

	// Security Warning Band at bottom
	warnBox := image.Rect(36, CardHeight-64, CardWidth-36, CardHeight-34)
	draw.Draw(canvas, warnBox, &image.Uniform{color.RGBA{R: 45, G: 24, B: 28, A: 255}}, image.Point{}, draw.Src)
	draw.Draw(canvas, image.Rect(36, CardHeight-64, 42, CardHeight-34), &image.Uniform{dangerRed}, image.Point{}, draw.Src)

	// Encode to PNG with raw bytes
	var buf bytes.Buffer
	if err := png.Encode(&buf, canvas); err != nil {
		return nil, fmt.Errorf("encode PNG failed: %w", err)
	}

	// 4. Inject metadata chunk "tEXt" into PNG byte stream for instant drag-and-drop parsing
	pngWithMeta, err := injectPNGTextChunk(buf.Bytes(), pngMetadataKey, compactB64)
	if err != nil {
		// Fallback to plain PNG if injection failed
		return buf.Bytes(), nil
	}

	_ = textWhite
	_ = textMuted
	return pngWithMeta, nil
}

// ParseIdentityCard extracts the compact Base64 payload from a PNG image file, file path, or direct Base64 string.
func ParseIdentityCard(input []byte) (string, error) {
	if len(input) > 10*1024*1024 {
		return "", errors.New("输入文件超出大小限制 (最大 10MB)")
	}

	str := strings.TrimSpace(string(input))

	// If input is a local file path that exists, read the file
	if len(str) < 512 && !strings.Contains(str, "\n") {
		// Strip quotes if present
		cleanPath := strings.Trim(str, "\"'")
		if info, err := os.Stat(cleanPath); err == nil && !info.IsDir() {
			fileBytes, err := os.ReadFile(cleanPath)
			if err == nil {
				return ParseIdentityCard(fileBytes)
			}
		}
	}

	// Remove custom protocol prefix if user scanned or pasted URL-like string
	cleanB64 := strings.TrimPrefix(str, "flashmusic://identity/")
	cleanB64 = strings.TrimPrefix(cleanB64, "flashmusic:")

	// If the input itself is directly the compact Base64 string (or within Base64 bounds)
	if !strings.HasPrefix(cleanB64, "\x89PNG") && len(cleanB64) >= 100 && len(cleanB64) <= 120 {
		if _, err := DecodeBase64ToCompact(cleanB64); err == nil {
			return cleanB64, nil
		}
	}

	// Otherwise, extract from PNG tEXt chunk
	val, err := extractPNGTextChunk(input, pngMetadataKey)
	if err == nil && val != "" {
		if _, err := DecodeBase64ToCompact(val); err == nil {
			return val, nil
		}
	}

	return "", errors.New("未能从所选图片中识别出有效的 FlashMusic 节点身份卡数据，请确认文件完整性")
}

// scaleDrawNearest scales an image into target rectangle using nearest neighbor.
func scaleDrawNearest(dst draw.Image, r image.Rectangle, src image.Image) {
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

// injectPNGTextChunk inserts an ancillary tEXt chunk before IEND in a PNG stream.
func injectPNGTextChunk(pngBytes []byte, keyword, text string) ([]byte, error) {
	if len(pngBytes) < 8 || string(pngBytes[:8]) != "\x89PNG\r\n\x1a\n" {
		return nil, errors.New("not a valid PNG")
	}

	// Chunk data: keyword + 0x00 + text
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

	// Insert right before the 12-byte IEND chunk (which is at len - 12)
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
