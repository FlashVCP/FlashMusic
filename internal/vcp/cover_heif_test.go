package vcp

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"runtime"
	"testing"
)

func buildBox(typ string, payload []byte) []byte {
	out := make([]byte, 8+len(payload))
	binary.BigEndian.PutUint32(out[0:4], uint32(len(out)))
	copy(out[4:8], typ)
	copy(out[8:], payload)
	return out
}

func buildTestHEICContainer() []byte {
	// ftyp: major="heic", minor=0, compat=["mif1","heic"]
	var ftypPayload []byte
	ftypPayload = append(ftypPayload, []byte("heic")...)
	ftypPayload = append(ftypPayload, 0, 0, 0, 0)
	ftypPayload = append(ftypPayload, []byte("mif1heic")...)
	ftyp := buildBox("ftyp", ftypPayload)

	// pitm: version=0, flags=0, entry=1
	pitm := buildBox("pitm", []byte{0, 0, 0, 0, 0, 1})

	// ispe (12 bytes): version+flags + width=1080 + height=1920
	ispeBody := make([]byte, 12)
	binary.BigEndian.PutUint32(ispeBody[4:8], 1080)
	binary.BigEndian.PutUint32(ispeBody[8:12], 1920)
	ispe := buildBox("ispe", ispeBody)

	// irot: angle=1 -> 90 deg
	irot := buildBox("irot", []byte{1})

	// hvcC (minimum 23+ bytes + 1 VPS NALU)
	hvccBody := make([]byte, 23)
	hvccBody[21] = 0x03 // 4-byte NALU length size
	hvccBody[22] = 0x01 // 1 NALU array
	hvccBody = append(hvccBody, 0x20, 0x00, 0x01) // array header (type=32 VPS, count=1)
	hvccBody = append(hvccBody, 0x00, 0x04, 0x40, 0x01, 0x0C, 0x01)
	hvcC := buildBox("hvcC", hvccBody)

	var ipcoPayload []byte
	ipcoPayload = append(ipcoPayload, ispe...)
	ipcoPayload = append(ipcoPayload, irot...)
	ipcoPayload = append(ipcoPayload, hvcC...)
	ipco := buildBox("ipco", ipcoPayload)

	// ipma: version+flags(0) + entry_count=1 + itemID=1 + assocCount=3 (prop 1,2,3)
	ipma := buildBox("ipma", []byte{
		0, 0, 0, 0,
		0, 0, 0, 1,
		0, 1,
		3,
		1, 2, 3,
	})
	iprp := buildBox("iprp", append(ipco, ipma...))

	// Single length-prefixed IDR slice stored inside mdat
	sliceBytes := []byte{0x00, 0x00, 0x00, 0x04, 0x26, 0x01, 0xAA, 0xBB}

	// Build iloc pointing to mdat payload offset once header sizes are known
	ilocBuilder := func(offset uint64) []byte {
		body := []byte{
			0, 0, 0, 0, // version=0, flags=0
			0x44,       // offset_size=4, length_size=4
			0x00,       // base_offset_size=0
			0, 1,       // item_count=1
			0, 1,       // item_id=1
			0, 0,       // data_reference_index=0
			0, 1,       // extent_count=1
			0, 0, 0, 0, // extent_offset placeholder
			0, 0, 0, 0, // extent_length placeholder
		}
		binary.BigEndian.PutUint32(body[14:18], uint32(offset))
		binary.BigEndian.PutUint32(body[18:22], uint32(len(sliceBytes)))
		return buildBox("iloc", body)
	}

	tmpMetaBody := append([]byte{0, 0, 0, 0}, pitm...)
	tmpMetaBody = append(tmpMetaBody, ilocBuilder(0)...)
	tmpMetaBody = append(tmpMetaBody, iprp...)
	tmpMeta := buildBox("meta", tmpMetaBody)
	mdatOffset := uint64(len(ftyp) + len(tmpMeta) + 8)

	metaBody := append([]byte{0, 0, 0, 0}, pitm...)
	metaBody = append(metaBody, ilocBuilder(mdatOffset)...)
	metaBody = append(metaBody, iprp...)
	meta := buildBox("meta", metaBody)
	mdat := buildBox("mdat", sliceBytes)

	var full []byte
	full = append(full, ftyp...)
	full = append(full, meta...)
	full = append(full, mdat...)
	return full
}

func TestCoverHEIFParserAndFallbackURL(t *testing.T) {
	heic := buildTestHEICContainer()
	if !IsHEIFData(heic) {
		t.Fatal("expected IsHEIFData=true for synthetic heic container")
	}
	if IsHEIFData([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0, 0, 0}) {
		t.Fatal("expected IsHEIFData=false for PNG bytes")
	}

	meta, err := ParseHEIFMetadata(heic)
	if err != nil {
		t.Fatalf("ParseHEIFMetadata failed: %v", err)
	}
	if meta.Width != 1080 || meta.Height != 1920 || meta.RotationDeg != 90 || len(meta.HVCC) == 0 {
		t.Fatalf("unexpected parsed HEIF metadata: %+v", meta)
	}

	annexB, _, err := ExtractHEIFAnnexB(heic)
	if err != nil {
		t.Fatalf("ExtractHEIFAnnexB failed: %v", err)
	}
	wantStart := []byte{0x00, 0x00, 0x00, 0x01, 0x40, 0x01, 0x0C, 0x01}
	if !bytes.Contains(annexB, wantStart) || !bytes.Contains(annexB, []byte{0x00, 0x00, 0x00, 0x01, 0x26, 0x01, 0xAA, 0xBB}) {
		t.Fatalf("ExtractHEIFAnnexB missing expected start codes/NALUs: %x", annexB)
	}

	alt1 := AlternateCoverURL("https://p3-reading-sign.fqnovelpic.com/novel-pic/abcdef1234567890abcdef12.heic?x=1")
	if alt1 != "https://p3-novel.byteimg.com/novel-pic/abcdef1234567890abcdef12~tplv-shrink:640:0.image" {
		t.Fatalf("unexpected AlternateCoverURL for fqnovelpic: %q", alt1)
	}
	alt2 := AlternateCoverURL("https://img.example.com/cover.heic?sig=1")
	if alt2 != "https://img.example.com/cover.jpeg?sig=1" {
		t.Fatalf("unexpected generic AlternateCoverURL: %q", alt2)
	}

	if runtime.GOOS == "windows" {
		// Verify Windows WIC COM vtable pipeline end-to-end with an encoded PNG input
		src := image.NewNRGBA(image.Rect(0, 0, 4, 4))
		src.SetNRGBA(0, 0, color.NRGBA{R: 255, G: 0, B: 0, A: 255})
		var pngBuf bytes.Buffer
		if err := png.Encode(&pngBuf, src); err != nil {
			t.Fatalf("png.Encode: %v", err)
		}
		outBytes, wicErr := decodeHEIFToPNG(pngBuf.Bytes())
		if wicErr != nil {
			t.Fatalf("Windows WIC COM pipeline failed: %v", wicErr)
		}
		decoded, err := png.Decode(bytes.NewReader(outBytes))
		if err != nil || decoded.Bounds().Dx() != 4 || decoded.Bounds().Dy() != 4 {
			t.Fatalf("WIC re-encoded PNG invalid: err=%v bounds=%v", err, decoded.Bounds())
		}
	}
}
