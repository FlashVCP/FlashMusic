package vcp

import (
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"math/bits"
	"sort"
	"strings"
)

// CencSample represents an encrypted byte segment within the ISO-BMFF container.
type CencSample struct {
	Start           int64
	End             int64
	IV              []byte // 16 bytes
	EncryptedOffset int64
}

// PreparedCenc holds the unmasked MP4 header and sample decrypt descriptors.
type PreparedCenc struct {
	Header  []byte
	Samples []CencSample
	KeyID   string
	Codec   string
}

type mp4Box struct {
	start int
	end   int
	body  int
	typ   string
}

func readU32(b []byte, at int) (uint32, error) {
	if at < 0 || at+4 > len(b) {
		return 0, errors.New("readU32 index out of range")
	}
	return binary.BigEndian.Uint32(b[at : at+4]), nil
}

func readI64(b []byte, at int) (int64, error) {
	if at < 0 || at+8 > len(b) {
		return 0, errors.New("readI64 index out of range")
	}
	return int64(binary.BigEndian.Uint64(b[at : at+8])), nil
}

func parseBox(data []byte, at int, limit int) (*mp4Box, error) {
	if at < 0 || at+8 > limit || at+8 > len(data) {
		return nil, nil
	}
	sizeU32, err := readU32(data, at)
	if err != nil {
		return nil, err
	}
	size := int64(sizeU32)
	header := 8
	if size == 1 {
		if at+16 > limit || at+16 > len(data) {
			return nil, nil
		}
		s64, err := readI64(data, at+8)
		if err != nil {
			return nil, err
		}
		size = s64
		header = 16
	} else if size == 0 {
		size = int64(limit - at)
	}

	if size < int64(header) || int64(at)+size > int64(limit) || int64(at)+size > int64(len(data)) {
		return nil, nil
	}

	boxType := string(data[at+4 : at+8])
	return &mp4Box{
		start: at,
		end:   at + int(size),
		body:  at + header,
		typ:   boxType,
	}, nil
}

func findChildBox(data []byte, targetType string, start int, limit int) (*mp4Box, error) {
	at := start
	for at < limit {
		child, err := parseBox(data, at, limit)
		if err != nil {
			return nil, err
		}
		if child == nil {
			return nil, fmt.Errorf("truncated child box searching for %s at %d", targetType, at)
		}
		if child.typ == targetType {
			return child, nil
		}
		at = child.end
	}
	return nil, nil
}

// FindHeaderEnd locates the end of the moov box from the beginning of an MP4 stream.
func FindHeaderEnd(first []byte, total int64) (int, error) {
	if len(first) < 16 || string(first[4:8]) != "ftyp" {
		return 0, errors.New("unsupported video container: missing ftyp")
	}
	ftypSize, err := readU32(first, 0)
	if err != nil {
		return 0, err
	}
	moovOffset := int(ftypSize)
	if moovOffset < 8 || moovOffset+8 > len(first) || string(first[moovOffset+4:moovOffset+8]) != "moov" {
		return 0, errors.New("video moov index not at beginning of file")
	}
	moovSizeU32, err := readU32(first, moovOffset)
	if err != nil {
		return 0, err
	}
	moovSize := int(moovSizeU32)
	end := moovOffset + moovSize
	if moovSize < 8 || (total > 0 && int64(end) > total) || end > 16*1024*1024 {
		return 0, fmt.Errorf("invalid moov header size: %d", moovSize)
	}
	return end, nil
}

// PrepareCenc unmasks ISO-BMFF encrypted headers and extracts sample encryption metadata.
func PrepareCenc(data []byte, expectedKeyID string) (*PreparedCenc, error) {
	if len(data) < 16 || len(data) > 16*1024*1024 {
		return nil, errors.New("invalid header data size")
	}
	ftypSize, err := readU32(data, 0)
	if err != nil {
		return nil, err
	}
	moov, err := parseBox(data, int(ftypSize), len(data))
	if err != nil || moov == nil || moov.typ != "moov" {
		return nil, errors.New("missing or invalid moov box")
	}

	header := make([]byte, len(data))
	copy(header, data)
	var samples []CencSample
	var resolvedKeyID string
	var resolvedCodec string

	cursor := moov.body
	for cursor < moov.end {
		track, err := parseBox(data, cursor, moov.end)
		if err != nil || track == nil {
			return nil, errors.New("corrupt track format")
		}
		cursor = track.end
		if track.typ != "trak" {
			continue
		}

		mdia, _ := findChildBox(data, "mdia", track.body, track.end)
		if mdia == nil {
			continue
		}
		minf, _ := findChildBox(data, "minf", mdia.body, mdia.end)
		if minf == nil {
			continue
		}
		stbl, _ := findChildBox(data, "stbl", minf.body, minf.end)
		if stbl == nil {
			continue
		}
		stsd, _ := findChildBox(data, "stsd", stbl.body, stbl.end)
		if stsd == nil {
			continue
		}

		isProtected, keyID, codec, err := patchStsdEntries(data, header, stsd, expectedKeyID)
		if err != nil || !isProtected {
			continue
		}
		if keyID != "" {
			resolvedKeyID = keyID
		}
		if codec != "" {
			resolvedCodec = codec
		}

		saiz, _ := findChildBox(data, "saiz", stbl.body, stbl.end)
		saio, _ := findChildBox(data, "saio", stbl.body, stbl.end)
		stsz, _ := findChildBox(data, "stsz", stbl.body, stbl.end)
		stsc, _ := findChildBox(data, "stsc", stbl.body, stbl.end)
		if saiz == nil || saio == nil || stsz == nil || stsc == nil {
			return nil, errors.New("missing cenc sample table auxiliary boxes (saiz/saio/stsz/stsc)")
		}

		chunks, _ := findChildBox(data, "stco", stbl.body, stbl.end)
		if chunks == nil {
			chunks, _ = findChildBox(data, "co64", stbl.body, stbl.end)
		}
		if chunks == nil {
			return nil, errors.New("missing chunk offset box (stco/co64)")
		}

		sampleCountU32, err := readU32(data, stsz.body+8)
		if err != nil || sampleCountU32 > 500000 {
			return nil, errors.New("invalid sample count")
		}
		n := int(sampleCountU32)
		defaultSizeU32, _ := readU32(data, stsz.body+4)
		defaultSize := int64(defaultSizeU32)

		sizes := make([]int64, n)
		for i := 0; i < n; i++ {
			if defaultSize > 0 {
				sizes[i] = defaultSize
			} else {
				s, _ := readU32(data, stsz.body+12+i*4)
				sizes[i] = int64(s)
			}
		}

		chunkCountU32, _ := readU32(data, chunks.body+4)
		chunkCount := int(chunkCountU32)
		width := 4
		if chunks.typ == "co64" {
			width = 8
		}
		offsets := make([]int64, chunkCount)
		for i := 0; i < chunkCount; i++ {
			if width == 8 {
				offsets[i], _ = readI64(data, chunks.body+8+i*width)
			} else {
				u, _ := readU32(data, chunks.body+8+i*width)
				offsets[i] = int64(u)
			}
		}

		entryCountU32, _ := readU32(data, stsc.body+4)
		entryCount := int(entryCountU32)
		if entryCount == 0 {
			return nil, errors.New("truncated stsc table")
		}
		type stscEntry struct {
			firstChunk uint32
			samplesPer uint32
		}
		entries := make([]stscEntry, entryCount)
		for i := 0; i < entryCount; i++ {
			fc, _ := readU32(data, stsc.body+8+i*12)
			spc, _ := readU32(data, stsc.body+12+i*12)
			entries[i] = stscEntry{firstChunk: fc, samplesPer: spc}
		}

		saizFlags, _ := readU32(data, saiz.body)
		sizeBase := saiz.body + 4
		if (saizFlags & 1) != 0 {
			sizeBase += 8
		}
		auxDefault := int(data[sizeBase])
		auxSizes := make([]int, n)
		for i := 0; i < n; i++ {
			if auxDefault > 0 {
				auxSizes[i] = auxDefault
			} else {
				auxSizes[i] = int(data[sizeBase+5+i])
			}
		}

		saioFlags, _ := readU32(data, saio.body)
		offsetBase := saio.body + 4
		if (saioFlags & 1) != 0 {
			offsetBase += 8
		}
		offsetWidth := 4
		if data[saio.body] == 1 {
			offsetWidth = 8
		}
		var auxOffset int64
		if offsetWidth == 8 {
			auxOffset, _ = readI64(data, offsetBase+4)
		} else {
			u, _ := readU32(data, offsetBase+4)
			auxOffset = int64(u)
		}

		sampleIdx := 0
		entryIdx := 0
		for chunk := 0; chunk < len(offsets); chunk++ {
			for entryIdx+1 < len(entries) && entries[entryIdx+1].firstChunk <= uint32(chunk+1) {
				entryIdx++
			}
			count := int(entries[entryIdx].samplesPer)
			pos := offsets[chunk]
			for k := 0; k < count && sampleIdx < n; k++ {
				length := sizes[sampleIdx]
				auxSize := auxSizes[sampleIdx]
				if pos < 0 || length <= 0 || auxSize < 8 {
					return nil, errors.New("invalid sample offset or size")
				}

				iv := make([]byte, 16)
				copy(iv, data[auxOffset:auxOffset+8])

				if auxSize == 8 {
					samples = append(samples, CencSample{
						Start:           pos,
						End:             pos + length,
						IV:              iv,
						EncryptedOffset: 0,
					})
				} else if auxSize >= 10 {
					subs := int(binary.BigEndian.Uint16(data[auxOffset+8 : auxOffset+10]))
					subPos := pos
					var encOffset int64
					for s := 0; s < subs; s++ {
						at := int(auxOffset) + 10 + s*6
						clearBytes := int64(binary.BigEndian.Uint16(data[at : at+2]))
						encBytes := int64(binary.BigEndian.Uint32(data[at+2 : at+6]))
						subPos += clearBytes
						if encBytes > 0 {
							samples = append(samples, CencSample{
								Start:           subPos,
								End:             subPos + encBytes,
								IV:              iv,
								EncryptedOffset: encOffset,
							})
						}
						encOffset += encBytes
						subPos += encBytes
					}
				}
				pos += length
				auxOffset += int64(auxSize)
				sampleIdx++
			}
		}
	}

	if len(samples) == 0 {
		return nil, errors.New("no encrypted samples found in cenc container")
	}

	sort.Slice(samples, func(i, j int) bool {
		return samples[i].Start < samples[j].Start
	})

	return &PreparedCenc{
		Header:  header,
		Samples: samples,
		KeyID:   resolvedKeyID,
		Codec:   resolvedCodec,
	}, nil
}

func patchStsdEntries(data []byte, header []byte, stsd *mp4Box, expectedKeyID string) (bool, string, string, error) {
	entry, err := parseBox(data, stsd.body+8, stsd.end)
	if err != nil || entry == nil {
		return false, "", "", errors.New("invalid sample description entry")
	}
	var size int
	switch entry.typ {
	case "encv":
		size = 78
	case "enca":
		size = 28
	default:
		return false, "", "", nil
	}

	sinf, _ := findChildBox(data, "sinf", entry.body+size, entry.end)
	if sinf == nil {
		return false, "", "", errors.New("missing sinf box")
	}
	frma, _ := findChildBox(data, "frma", sinf.body, sinf.end)
	schm, _ := findChildBox(data, "schm", sinf.body, sinf.end)
	schi, _ := findChildBox(data, "schi", sinf.body, sinf.end)
	if frma == nil || schm == nil || schi == nil {
		return false, "", "", errors.New("missing drm scheme boxes (frma/schm/schi)")
	}
	tenc, _ := findChildBox(data, "tenc", schi.body, schi.end)
	if tenc == nil {
		return false, "", "", errors.New("missing tenc box")
	}

	kid := hex.EncodeToString(data[tenc.body+8 : tenc.body+24])
	if expectedKeyID != "" && !strings.EqualFold(kid, expectedKeyID) {
		return false, "", "", fmt.Errorf("key id mismatch: %s != %s", kid, expectedKeyID)
	}

	originalCodec := string(data[frma.body : frma.body+4])
	// Unmask entry box type: encv -> hvc1/avc1 in header copy
	copy(header[entry.start+4:entry.start+8], data[frma.body:frma.body+4])
	// Replace sinf box with 'free'
	copy(header[sinf.start+4:sinf.start+8], []byte("free"))
	// Zero fill sinf body
	for i := sinf.body; i < sinf.end; i++ {
		header[i] = 0
	}

	return true, kid, originalCodec, nil
}

var mask128 = new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 128), big.NewInt(1))

// DecryptCencChunk decrypts arbitrary byte ranges on-the-fly using AES-128-CTR hardware instructions.
func DecryptCencChunk(data []byte, start int64, key []byte, prep *PreparedCenc) ([]byte, error) {
	if len(data) == 0 {
		return data, nil
	}
	if len(key) != 16 {
		return nil, errors.New("cenc aes-ctr requires 16-byte key")
	}
	result := make([]byte, len(data))
	copy(result, data)
	end := start + int64(len(data))

	// Copy patched unencrypted header if start intersects with header
	if start < int64(len(prep.Header)) {
		copyLen := int64(len(prep.Header)) - start
		if copyLen > int64(len(data)) {
			copyLen = int64(len(data))
		}
		copy(result[0:copyLen], prep.Header[start:start+copyLen])
	}

	samples := prep.Samples
	// Binary search for lowest sample that might overlap
	low := sort.Search(len(samples), func(i int) bool {
		return samples[i].End > start
	})

	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}

	for i := low; i < len(samples); i++ {
		s := samples[i]
		if s.Start >= end {
			break
		}
		begin := start
		if s.Start > begin {
			begin = s.Start
		}
		stop := end
		if s.End < stop {
			stop = s.End
		}
		if begin >= stop {
			continue
		}

		relative := begin - s.Start + s.EncryptedOffset
		skip := int(relative % 16)
		blockIndex := relative / 16

		ivInt := new(big.Int).SetBytes(s.IV)
		ivInt.Add(ivInt, big.NewInt(blockIndex))
		ivInt.And(ivInt, mask128)

		ivBytes := make([]byte, 16)
		cb := ivInt.Bytes()
		if len(cb) >= 16 {
			copy(ivBytes, cb[len(cb)-16:])
		} else {
			copy(ivBytes[16-len(cb):], cb)
		}

		ctr := cipher.NewCTR(block, ivBytes)
		if skip > 0 {
			discard := make([]byte, skip)
			ctr.XORKeyStream(discard, discard)
		}

		dstOffset := int(begin - start)
		chunkLen := int(stop - begin)
		ctr.XORKeyStream(result[dstOffset:dstOffset+chunkLen], result[dstOffset:dstOffset+chunkLen])
	}

	return result, nil
}

// DeriveContentKey extracts and derives the 16-byte (32 hex characters) AES-CTR CENC key
// from the official spade_a key payload purely in-memory using bitwise reverse engineering.
func DeriveContentKey(spadeA string) string {
	s := strings.TrimSpace(spadeA)
	if s == "" {
		return ""
	}
	s = strings.ReplaceAll(s, "-", "+")
	s = strings.ReplaceAll(s, "_", "/")
	switch len(s) % 4 {
	case 2:
		s += "=="
	case 3:
		s += "="
	}
	raw, err := base64.StdEncoding.DecodeString(s)
	if err != nil || len(raw) < 3 {
		return ""
	}
	v8 := len(raw) - int(raw[0]^raw[1]^raw[2]) + 47
	if v8 > len(raw)-1 {
		v8 = len(raw) - 1
	}
	if v8 < 33 {
		return ""
	}
	work := make([]byte, v8)
	copy(work, raw[1:1+v8])
	a := byte(85)
	b := byte(246)
	for i := 0; i < v8; i++ {
		old := work[i]
		previous := b
		if i&1 != 0 {
			previous = a
			a = old
		} else {
			b = old
		}
		pop := byte(bits.OnesCount(uint(i)))
		work[i] = byte(int(-21) - int(pop) + int(previous^old))
	}
	if len(work) < 33 {
		return ""
	}
	hexKey := strings.ToLower(string(work[1:33]))
	for _, c := range hexKey {
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return ""
		}
	}
	return hexKey
}
