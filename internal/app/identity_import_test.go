package app

import (
	"bytes"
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
