package vcp

import (
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
)

// HEIFMetadata captures parsed container and bitstream metadata from an ISOBMFF/HEIC cover image.
type HEIFMetadata struct {
	MajorBrand       string
	CompatibleBrands []string
	PrimaryItemID    uint32
	Width            int
	Height           int
	RotationDeg      int
	MirrorAxis       int // 0=none, 1=vertical flip (top-bottom), 2=horizontal flip (left-right)
	HVCC             []byte
	Payload          []byte
}

type ilocExtent struct {
	offset uint64
	length uint64
}

type ilocItem struct {
	itemID             uint32
	constructionMethod uint8
	baseOffset         uint64
	extents            []ilocExtent
}

// IsHEIFData reports whether raw starts with an ISOBMFF ftyp header identifying HEIC/HEIF/AVIF.
func IsHEIFData(raw []byte) bool {
	if len(raw) < 12 {
		return false
	}
	if string(raw[4:8]) != "ftyp" {
		return false
	}
	boxSize := int(binary.BigEndian.Uint32(raw[0:4]))
	if boxSize < 12 || boxSize > len(raw) {
		boxSize = len(raw)
	}
	for off := 8; off+4 <= boxSize; off += 4 {
		if off == 12 {
			// major brand version uint32
			continue
		}
		if isHEIFBrand(string(raw[off : off+4])) {
			return true
		}
	}
	return false
}

func isHEIFBrand(brand string) bool {
	switch brand {
	case "heic", "heix", "hevc", "hevx", "heim", "heis", "hevm", "hevs", "mif1", "msf1", "avif", "avis":
		return true
	default:
		return false
	}
}

// ParseHEIFMetadata inspects ISOBMFF boxes in a HEIC/HEIF payload and extracts primary item geometry,
// rotation, hvcC configuration, and compressed payload bytes.
func ParseHEIFMetadata(raw []byte) (*HEIFMetadata, error) {
	if len(raw) < 12 || string(raw[4:8]) != "ftyp" {
		return nil, errors.New("not an ISOBMFF container")
	}
	meta := &HEIFMetadata{}
	var mdatPayload []byte
	var idatPayload []byte
	var ilocItems map[uint32]ilocItem
	type heifProp struct {
		kind   string
		width  int
		height int
		rot    int
		mirror int
		hvcc   []byte
	}
	var props []heifProp
	ipma := make(map[uint32][]int)

	if err := walkISOBMFFBoxes(raw, 0, len(raw), func(typ string, payload []byte) error {
		switch typ {
		case "ftyp":
			if len(payload) >= 4 {
				meta.MajorBrand = string(payload[0:4])
			}
			for i := 8; i+4 <= len(payload); i += 4 {
				meta.CompatibleBrands = append(meta.CompatibleBrands, string(payload[i:i+4]))
			}
		case "meta":
			// FullBox (4 bytes version+flags) followed by child boxes.
			if len(payload) < 4 {
				return nil
			}
			return walkISOBMFFBoxes(payload, 4, len(payload), func(subTyp string, subBody []byte) error {
				switch subTyp {
				case "pitm":
					if len(subBody) >= 6 {
						ver := subBody[0]
						if ver == 0 {
							meta.PrimaryItemID = uint32(binary.BigEndian.Uint16(subBody[4:6]))
						} else if len(subBody) >= 8 {
							meta.PrimaryItemID = binary.BigEndian.Uint32(subBody[4:8])
						}
					}
				case "iloc":
					ilocItems = parseHEIFIlocBox(subBody)
				case "idat":
					idatPayload = subBody
				case "iprp":
					return walkISOBMFFBoxes(subBody, 0, len(subBody), func(ipTyp string, ipBody []byte) error {
						switch ipTyp {
						case "ipco":
							return walkISOBMFFBoxes(ipBody, 0, len(ipBody), func(pTyp string, pBody []byte) error {
								p := heifProp{kind: pTyp}
								switch pTyp {
								case "ispe":
									if len(pBody) >= 12 {
										p.width = int(binary.BigEndian.Uint32(pBody[4:8]))
										p.height = int(binary.BigEndian.Uint32(pBody[8:12]))
									}
								case "irot":
									if len(pBody) >= 1 {
										p.rot = (int(pBody[0]&0x03) * 90) % 360
									}
								case "imir":
									if len(pBody) >= 1 {
										p.mirror = int(pBody[0]&0x01) + 1
									}
								case "hvcC":
									p.hvcc = append([]byte(nil), pBody...)
								}
								props = append(props, p)
								return nil
							})
						case "ipma":
							ipma = parseHEIFIpmaBox(ipBody)
						}
						return nil
					})
				}
				return nil
			})
		case "mdat":
			if len(mdatPayload) == 0 {
				mdatPayload = payload
			}
		}
		return nil
	}); err != nil {
		return nil, err
	}

	if !isHEIFBrand(meta.MajorBrand) {
		matched := false
		for _, b := range meta.CompatibleBrands {
			if isHEIFBrand(b) {
				matched = true
				break
			}
		}
		if !matched {
			return nil, fmt.Errorf("unexpected ISOBMFF brand %q", meta.MajorBrand)
		}
	}

	if meta.PrimaryItemID == 0 && len(ipma) > 0 {
		for id := range ipma {
			meta.PrimaryItemID = id
			break
		}
	}
	if propIDs, ok := ipma[meta.PrimaryItemID]; ok {
		for _, idx := range propIDs {
			if idx >= 1 && idx <= len(props) {
				p := props[idx-1]
				if p.width > 0 && p.height > 0 {
					meta.Width, meta.Height = p.width, p.height
				}
				if p.rot != 0 {
					meta.RotationDeg = p.rot
				}
				if p.mirror != 0 {
					meta.MirrorAxis = p.mirror
				}
				if len(p.hvcc) > 0 {
					meta.HVCC = p.hvcc
				}
			}
		}
	} else {
		// Fallback to first available property entries when ipma doesn't enumerate primary item.
		for _, p := range props {
			if meta.Width == 0 && p.width > 0 {
				meta.Width, meta.Height = p.width, p.height
			}
			if len(meta.HVCC) == 0 && len(p.hvcc) > 0 {
				meta.HVCC = p.hvcc
			}
		}
	}

	if item, ok := ilocItems[meta.PrimaryItemID]; ok {
		var joined []byte
		for _, ext := range item.extents {
			off := item.baseOffset + ext.offset
			switch item.constructionMethod {
			case 0: // file offsets
				if off+ext.length <= uint64(len(raw)) {
					joined = append(joined, raw[off:off+ext.length]...)
				}
			case 1: // idat offsets
				if off+ext.length <= uint64(len(idatPayload)) {
					joined = append(joined, idatPayload[off:off+ext.length]...)
				}
			}
		}
		meta.Payload = joined
	}
	if len(meta.Payload) == 0 && len(mdatPayload) > 0 {
		meta.Payload = mdatPayload
	}

	return meta, nil
}

// ExtractHEIFAnnexB builds an Annex-B HEVC bitstream from a HEIC container's hvcC and primary item payload.
func ExtractHEIFAnnexB(raw []byte) ([]byte, *HEIFMetadata, error) {
	meta, err := ParseHEIFMetadata(raw)
	if err != nil {
		return nil, nil, err
	}
	if len(meta.HVCC) < 23 {
		return nil, meta, errors.New("missing or truncated hvcC box")
	}
	nalSizeLen := int(meta.HVCC[21]&0x03) + 1
	numArrays := int(meta.HVCC[22])
	pos := 23
	var out []byte
	startCode := []byte{0x00, 0x00, 0x00, 0x01}

	for a := 0; a < numArrays && pos+3 <= len(meta.HVCC); a++ {
		numNalus := int(binary.BigEndian.Uint16(meta.HVCC[pos+1 : pos+3]))
		pos += 3
		for n := 0; n < numNalus && pos+2 <= len(meta.HVCC); n++ {
			nalLen := int(binary.BigEndian.Uint16(meta.HVCC[pos : pos+2]))
			pos += 2
			if pos+nalLen > len(meta.HVCC) {
				break
			}
			out = append(out, startCode...)
			out = append(out, meta.HVCC[pos:pos+nalLen]...)
			pos += nalLen
		}
	}

	// Convert length-prefixed slices from primary item payload.
	payload := meta.Payload
	for p := 0; p+nalSizeLen <= len(payload); {
		var sliceLen int
		for b := 0; b < nalSizeLen; b++ {
			sliceLen = (sliceLen << 8) | int(payload[p+b])
		}
		p += nalSizeLen
		if sliceLen <= 0 || p+sliceLen > len(payload) {
			break
		}
		out = append(out, startCode...)
		out = append(out, payload[p:p+sliceLen]...)
		p += sliceLen
	}
	return out, meta, nil
}

// NormalizeCoverImageBytes detects raw HEIC/HEIF containers and attempts native platform transcoding to PNG
// so Go's image.Decode and ui.DecodeBitmap can render them without external tools.
func NormalizeCoverImageBytes(raw []byte) []byte {
	if !IsHEIFData(raw) {
		return raw
	}
	if pngBytes, err := decodeHEIFToPNG(raw); err == nil && len(pngBytes) > 0 {
		return pngBytes
	}
	return raw
}

// AlternateCoverURL returns a CDN-transcoded fallback image URL when raw bytes are HEIC and local decoding is unavailable.
func AlternateCoverURL(rawURL string) string {
	u := strings.TrimSpace(rawURL)
	if u == "" {
		return ""
	}
	if norm := normalizeSearchCoverURL(u); norm != u {
		return norm
	}
	if idx := strings.Index(strings.ToLower(u), ".heic"); idx >= 0 {
		return u[:idx] + ".jpeg" + u[idx+len(".heic"):]
	}
	return ""
}

func walkISOBMFFBoxes(buf []byte, start, end int, fn func(typ string, payload []byte) error) error {
	if end > len(buf) {
		end = len(buf)
	}
	pos := start
	for pos+8 <= end {
		sz32 := binary.BigEndian.Uint32(buf[pos : pos+4])
		typ := string(buf[pos+4 : pos+8])
		hdrLen := 8
		var boxSize int64
		if sz32 == 1 {
			if pos+16 > end {
				break
			}
			boxSize = int64(binary.BigEndian.Uint64(buf[pos+8 : pos+16]))
			hdrLen = 16
		} else if sz32 == 0 {
			boxSize = int64(end - pos)
		} else {
			boxSize = int64(sz32)
		}
		if boxSize < int64(hdrLen) || int64(pos)+boxSize > int64(end) {
			break
		}
		payload := buf[pos+hdrLen : pos+int(boxSize)]
		if err := fn(typ, payload); err != nil {
			return err
		}
		pos += int(boxSize)
	}
	return nil
}

func parseHEIFIlocBox(body []byte) map[uint32]ilocItem {
	res := make(map[uint32]ilocItem)
	if len(body) < 8 {
		return res
	}
	ver := body[0]
	offsetSize := int(body[4] >> 4)
	lengthSize := int(body[4] & 0x0F)
	baseOffsetSize := int(body[5] >> 4)
	indexSize := 0
	if ver == 1 || ver == 2 {
		indexSize = int(body[5] & 0x0F)
	}
	pos := 6
	var itemCount int
	if ver < 2 {
		if pos+2 > len(body) {
			return res
		}
		itemCount = int(binary.BigEndian.Uint16(body[pos : pos+2]))
		pos += 2
	} else {
		if pos+4 > len(body) {
			return res
		}
		itemCount = int(binary.BigEndian.Uint32(body[pos : pos+4]))
		pos += 4
	}
	for i := 0; i < itemCount; i++ {
		var item ilocItem
		if ver < 2 {
			if pos+2 > len(body) {
				break
			}
			item.itemID = uint32(binary.BigEndian.Uint16(body[pos : pos+2]))
			pos += 2
		} else {
			if pos+4 > len(body) {
				break
			}
			item.itemID = binary.BigEndian.Uint32(body[pos : pos+4])
			pos += 4
		}
		if ver == 1 || ver == 2 {
			if pos+2 > len(body) {
				break
			}
			item.constructionMethod = body[pos+1] & 0x0F
			pos += 2
		}
		if pos+2 > len(body) {
			break
		}
		// data_reference_index
		pos += 2
		if pos+baseOffsetSize > len(body) {
			break
		}
		item.baseOffset = readUintBE(body[pos : pos+baseOffsetSize])
		pos += baseOffsetSize
		if pos+2 > len(body) {
			break
		}
		extentCount := int(binary.BigEndian.Uint16(body[pos : pos+2]))
		pos += 2
		for e := 0; e < extentCount; e++ {
			if (ver == 1 || ver == 2) && indexSize > 0 {
				if pos+indexSize > len(body) {
					break
				}
				pos += indexSize
			}
			if pos+offsetSize+lengthSize > len(body) {
				break
			}
			off := readUintBE(body[pos : pos+offsetSize])
			pos += offsetSize
			ln := readUintBE(body[pos : pos+lengthSize])
			pos += lengthSize
			item.extents = append(item.extents, ilocExtent{offset: off, length: ln})
		}
		res[item.itemID] = item
	}
	return res
}

func parseHEIFIpmaBox(body []byte) map[uint32][]int {
	res := make(map[uint32][]int)
	if len(body) < 8 {
		return res
	}
	ver := body[0]
	flags := binary.BigEndian.Uint32([]byte{0, body[1], body[2], body[3]})
	entryCount := int(binary.BigEndian.Uint32(body[4:8]))
	pos := 8
	for i := 0; i < entryCount; i++ {
		var itemID uint32
		if ver < 1 {
			if pos+2 > len(body) {
				break
			}
			itemID = uint32(binary.BigEndian.Uint16(body[pos : pos+2]))
			pos += 2
		} else {
			if pos+4 > len(body) {
				break
			}
			itemID = binary.BigEndian.Uint32(body[pos : pos+4])
			pos += 4
		}
		if pos+1 > len(body) {
			break
		}
		assocCount := int(body[pos])
		pos++
		var propIndices []int
		for a := 0; a < assocCount; a++ {
			if flags&1 != 0 {
				if pos+2 > len(body) {
					break
				}
				val := binary.BigEndian.Uint16(body[pos : pos+2])
				pos += 2
				propIndices = append(propIndices, int(val&0x7FFF))
			} else {
				if pos+1 > len(body) {
					break
				}
				propIndices = append(propIndices, int(body[pos]&0x7F))
				pos++
			}
		}
		res[itemID] = propIndices
	}
	return res
}

func readUintBE(b []byte) uint64 {
	var v uint64
	for _, x := range b {
		v = (v << 8) | uint64(x)
	}
	return v
}
