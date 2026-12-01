package vcp

import (
	"bytes"
	"crypto/md5"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"math"
	"math/bits"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Pure Go implementation of Android v04.10.03 V5 playback signing
// Aligned byte-for-byte with client-tv Signer.kt (mobileV5 = true)

var (
	v5Magic, _   = hex.DecodeString("2d4b4fca49750d433fb5ae2c226dcc56")
	v5SignKey, _ = hex.DecodeString("b23c2a470a20d105dc3f8c4438f8272ed46d6c89ffdcdedd5108698d26e9489d")
	v5Sbox, _    = hex.DecodeString(
		"53290fe9e51f316f90f74a7e034d367784ab49237cd0135cdc632c322fd3be0e2624a417ecd9151a7ff64f60730a87f9445ec6ada2f865d22b696c4188f24c0d" +
			"f37b75510b939f6bc2fe6883e68bc8c722181ba0bdb08c9871b50c9a16b46eea8eed20ba4b8a14e0fcf1468dbbef05a93e5a9d7dcf06898635c1fd99f5de287a" +
			"80c594daaab19b6279fbd75070cb52eb2555c456e39e7839853874e2f0013ac0b64742d8ca10e4b79c955de8b843ce4ed464a6a72ed508091c92e7b3eedd1e1d" +
			"d12afac321618fa3d65f9167c982f43d66a53c6a1997585b346dbf9672ff37cdbc073b2dae11453304df00815476b2a13fccdb30b957a8acafe1274002485912" +
			"38922563e36406d37a24100b7902a028044e218453c2a399199c9d13dc40c55ba67e502273850ebdc1a2e2188b8f2d9e3cb909b8c46a2a9f4a6dd93007eafa65" +
			"b7b3a881aa908cc74f0ad76bbbb58617c37012ca05a469fd44e62eecf1e4272ce860c0ae5eadf99b20d8f0234174006f3f110d7657d01645d4eff8f71471cbfe" +
			"1cb2f52648727bf3c9de55153e031b4d61757db63dbf7782eeafe9018a8891362fb14759ac32bab03b349aeb5a377c5156be4c8dfbe13a684bda39cf836697c8" +
			"94545fe0f2491acea9fc6252f4ff1e0fe72bd2df6e67a7f635e5bcc6d1a5dd951d89960887a18eb40c785cdb1f80ed42299333ab98cdd67f316cd54346585dcc" +
			"d759fb722789b08807cc0fda293f7e5e1819bb0353517020b31d3d00374952bea2c421e862040a9ec892a05b266b7a0d0cc316f483b81af39715657ffe32ad8d" +
			"e0c13077646035236ee5363e5f900e9a7cf850a81cd9960b6df73317226f99eaa6fff15cec34acb98246639b918ab2851466a7cdfc4ad1b52c2ae95a58d3734e" +
			"47ddd5b7560193f644ef9c408b7dee39b4d6aabf4de761e3252d4c7ba3843187745d55e6a5db05d42b45caed43c0c5d0b64bfa9d94a4a9d8f2f0e1a108dcfd28" +
			"8fd2bc1fc7bd675412138169cb09249875ba3b68cfb11180afae104fc9789571c6dfce02413886796ae21e3c488cc21b9f423a066c2eabf98e2fdeeb5776e4f5" +
			"d09a515ba58cbbab3e37b09fd4f6d9244df80512e84cd7956be301cf64f1429d58577cc241f3a2c655144f81aaf95a4e108da894b38970561ae9002619fbbac9" +
			"1fa922ed202bfc62cb08e0de2a7f3631435f8b47c8a3c563b4db4071ce74c46da6fa696a9e282d1e825d663b93bfd56c48dce1884bb10fccea063929f746443f" +
			"d830a4232e53da21a1f2d1bdfebc3a02c10a1b8ad31d04fd616590d272ac737e98eb33af60528716bee78ec0ee8699031177277d9cff32542c67caf5f4459168" +
			"1335ae0e178f3409a7803db83892dde5b9b7f0c750e24aef077badd678a09b850b84ec1597e4963cb5e675df1c0d6fb618496ecd76c35c798325590c2fb27a5e")

	v5HashTable = [64]uint32{
		0xebb64faf, 0x07aadcc2, 0xcf3187bf, 0xe01138ff, 0x6d0bfcff, 0x5a30a3be, 0xb41ad638, 0x34180eb8,
		0xf233eb6f, 0xb1a584cc, 0xccc30dc7, 0x47d1db51, 0xd55653de, 0x70a84fa1, 0x57473c12, 0xf76f0288,
		0x2c077f0a, 0xda0dcad0, 0xfbb86f6c, 0xfdc4cf00, 0x688a020d, 0xe676c6a6, 0x8cd6338b, 0x1a3c8d0e,
		0xcce8b06b, 0x6ad0ed0b, 0xa0522717, 0xdc71ac83, 0x2285db71, 0xd5b4dda6, 0x736f8650, 0x6560306c,
		0x617ce2a6, 0xe423417e, 0x0a40e143, 0x544e4032, 0x88dffb2a, 0x716c1ae0, 0x4c467a88, 0x05b23bb3,
		0xe1d0b866, 0xbaa3dcb8, 0xae3374d3, 0xc3381a50, 0x1702f75b, 0xfe6da368, 0xf0b4cf48, 0x4e0ffbb8,
		0x72aad10d, 0x26c53a3d, 0xf2bce0f6, 0xb4557581, 0x4a257fdd, 0x8c3182a2, 0xab0b3b86, 0x3d5dfb14,
		0x4f103634, 0xd37b52d7, 0x444eff16, 0xeb0a33d1, 0x6ca86f6e, 0x00284ba7, 0x08387cfa, 0x5fb37586,
	}

	v5ProcessOnce    sync.Once
	v5ProcessStarted int64
	v5DeviceToken    string
)

const (
	v5License = "646637794"
	v5Field21 = 312
)

func initV5ProcessState() {
	v5ProcessOnce.Do(func() {
		v5ProcessStarted = time.Now().UnixMilli()
		b := make([]byte, 18)
		_, _ = rand.Read(b)
		nonce := base64.RawURLEncoding.EncodeToString(b)
		if len(nonce) == 25 && strings.HasPrefix(nonce, "A") {
			v5DeviceToken = nonce
		} else {
			padded := nonce + "AAAAAAAAAAAAAAAAAAAAAAAA"
			v5DeviceToken = "A" + padded[:24]
		}
	})
}

// --- Pure Go SM3 ---

func sm3Sum(msg []byte) []byte {
	iv := [8]uint32{
		0x7380166f, 0x4914b2b9, 0x172442d7, 0xda8a0600,
		0xa96f30bc, 0x163138aa, 0xe38dee4d, 0xb0fb0e4e,
	}
	bitLen := uint64(len(msg)) * 8
	padded := make([]byte, len(msg)+1)
	copy(padded, msg)
	padded[len(msg)] = 0x80
	for len(padded)%64 != 56 {
		padded = append(padded, 0)
	}
	var lenBuf [8]byte
	binary.BigEndian.PutUint64(lenBuf[:], bitLen)
	padded = append(padded, lenBuf[:]...)

	var w [68]uint32
	var w1 [64]uint32

	p0 := func(x uint32) uint32 { return x ^ bits.RotateLeft32(x, 9) ^ bits.RotateLeft32(x, 17) }
	p1 := func(x uint32) uint32 { return x ^ bits.RotateLeft32(x, 15) ^ bits.RotateLeft32(x, 23) }

	for off := 0; off < len(padded); off += 64 {
		block := padded[off : off+64]
		for i := 0; i < 16; i++ {
			w[i] = binary.BigEndian.Uint32(block[i*4 : i*4+4])
		}
		for i := 16; i < 68; i++ {
			w[i] = p1(w[i-16]^w[i-9]^bits.RotateLeft32(w[i-3], 15)) ^ bits.RotateLeft32(w[i-13], 7) ^ w[i-6]
		}
		for i := 0; i < 64; i++ {
			w1[i] = w[i] ^ w[i+4]
		}
		a, b, c, d, e, f, g, h := iv[0], iv[1], iv[2], iv[3], iv[4], iv[5], iv[6], iv[7]
		for j := 0; j < 64; j++ {
			var tj uint32 = 0x79cc4519
			if j >= 16 {
				tj = 0x7a879d8a
			}
			ss1 := bits.RotateLeft32(bits.RotateLeft32(a, 12)+e+bits.RotateLeft32(tj, j%32), 7)
			ss2 := ss1 ^ bits.RotateLeft32(a, 12)
			var ff, gg uint32
			if j < 16 {
				ff = a ^ b ^ c
				gg = e ^ f ^ g
			} else {
				ff = (a & b) | (a & c) | (b & c)
				gg = (e & f) | (^e & g)
			}
			tt1 := ff + d + ss2 + w1[j]
			tt2 := gg + h + ss1 + w[j]
			d = c
			c = bits.RotateLeft32(b, 9)
			b = a
			a = tt1
			h = g
			g = bits.RotateLeft32(f, 19)
			f = e
			e = p0(tt2)
		}
		iv[0] ^= a
		iv[1] ^= b
		iv[2] ^= c
		iv[3] ^= d
		iv[4] ^= e
		iv[5] ^= f
		iv[6] ^= g
		iv[7] ^= h
	}
	out := make([]byte, 32)
	for i := 0; i < 8; i++ {
		binary.BigEndian.PutUint32(out[i*4:i*4+4], iv[i])
	}
	return out
}

// --- Helpers ---

func v5LE32(v uint32) []byte {
	var b [4]byte
	binary.LittleEndian.PutUint32(b[:], v)
	return b[:]
}

func v5BE32(v uint32) []byte {
	var b [4]byte
	binary.BigEndian.PutUint32(b[:], v)
	return b[:]
}

func v5LE64(v uint64) []byte {
	var b [8]byte
	binary.LittleEndian.PutUint64(b[:], v)
	return b[:]
}

func v5XOR(a, b []byte) []byte {
	out := make([]byte, len(a))
	for i := range a {
		out[i] = a[i] ^ b[i%len(b)]
	}
	return out
}

func v5RandU32() uint32 {
	var b [4]byte
	_, _ = rand.Read(b[:])
	return binary.LittleEndian.Uint32(b[:])
}

func v5EncodeComponent(s string) string {
	enc := url.QueryEscape(s)
	enc = strings.ReplaceAll(enc, "+", "%20")
	enc = strings.ReplaceAll(enc, "%7E", "~")
	return enc
}

type v5KV struct {
	K string
	V string
}

func v5EncodeQuery(pairs []v5KV) string {
	var sb strings.Builder
	for i, kv := range pairs {
		if i > 0 {
			sb.WriteByte('&')
		}
		sb.WriteString(v5EncodeComponent(kv.K))
		sb.WriteByte('=')
		sb.WriteString(v5EncodeComponent(kv.V))
	}
	return sb.String()
}

// --- Protobuf writer ---

type v5Field struct {
	tag   int
	kind  string // "sint", "float", "bytes", "string"
	ival  int64
	fval  float32
	bval  []byte
	sval  string
}

func v5WriteVarint(buf *bytes.Buffer, v uint64) {
	for v > 127 {
		buf.WriteByte(byte((v & 127) | 128))
		v >>= 7
	}
	buf.WriteByte(byte(v))
}

func v5Proto(fields ...v5Field) []byte {
	var buf bytes.Buffer
	for _, fld := range fields {
		switch fld.kind {
		case "sint":
			v5WriteVarint(&buf, uint64(fld.tag)<<3)
			var zz uint64
			if fld.ival < 0 {
				zz = uint64(-fld.ival*2 - 1)
			} else {
				zz = uint64(fld.ival * 2)
			}
			v5WriteVarint(&buf, zz)
		case "float":
			v5WriteVarint(&buf, (uint64(fld.tag)<<3)|5)
			var fb [4]byte
			binary.LittleEndian.PutUint32(fb[:], math.Float32bits(fld.fval))
			buf.Write(fb[:])
		case "bytes":
			if len(fld.bval) > 0 {
				v5WriteVarint(&buf, (uint64(fld.tag)<<3)|2)
				v5WriteVarint(&buf, uint64(len(fld.bval)))
				buf.Write(fld.bval)
			}
		default:
			if len(fld.sval) > 0 {
				v5WriteVarint(&buf, (uint64(fld.tag)<<3)|2)
				v5WriteVarint(&buf, uint64(len(fld.sval)))
				buf.WriteString(fld.sval)
			}
		}
	}
	return buf.Bytes()
}

// --- V5 IV / Branch / hashF13 ---

func v5GetIV(initial uint32, data []byte) uint32 {
	v := initial
	for i, b := range data {
		if i&1 == 0 {
			v = (v >> 4) ^ v ^ (v << 6) ^ uint32(b)
		} else {
			v = ^((v >> 7) ^ v ^ (uint32(b) | (v << 12)))
		}
	}
	return v
}

func v5IV(querySm3, bodyMd5 []byte, ts uint32) uint32 {
	return v5GetIV(v5GetIV(v5GetIV(0x20230928, querySm3), bodyMd5), v5LE32(ts))
}

func v5SumMd5(data []byte) uint32 {
	var check uint32 = 0x20220420
	for i := 0; i < 12; i++ {
		shift := uint(5)
		if i&1 == 0 {
			shift = 3
		}
		temp := (check >> shift) ^ check
		if i&1 == 0 {
			check = uint32(data[i]) ^ (check << 7)
		} else {
			check = ^(uint32(data[i]) | (check << 11))
		}
		check ^= temp
	}
	return (check | 4) ^ 0x1000000
}

func v5HashF13(querySm3, bodyMd5 []byte, ts uint32) []byte {
	const ivV1 uint32 = 0x9d4a97c2
	count := ivV1 + ts
	var tt [64]uint32
	rot := int((count + 1) & 255)
	for i := 0; i < 64; i++ {
		tt[i] = bits.RotateLeft32(v5HashTable[i], -rot)
	}
	shift := uint((count + 2) & 7)
	padSrc := [4]uint32{0xfa, 0x45, 0x61, 0xd7}
	pad := make([]byte, 4)
	for i, v := range padSrc {
		pad[i] = byte((v | (v << 8)) >> shift)
	}
	tail, _ := hex.DecodeString("00000000000001a0")
	data := make([]byte, 0, 64)
	data = append(data, querySm3...)
	data = append(data, bodyMd5...)
	data = append(data, v5LE32(ts)...)
	data = append(data, pad...)
	data = append(data, tail...)

	di := make([]uint32, 16, 128)
	for i := 0; i < 16; i++ {
		di[i] = binary.BigEndian.Uint32(data[i*4 : i*4+4])
	}
	for i := 0; i < 112; i++ {
		x := di[i+1]
		y := di[i+14]
		di = append(di,
			di[i]+di[i+9]+
				(bits.RotateLeft32(x, 14)^bits.RotateLeft32(x, 25)^(x>>3))+
				(bits.RotateLeft32(y, 13)^bits.RotateLeft32(y, 15)^(y>>10)))
	}
	initSeeds := [8]uint32{
		0x7aba4fc8, 0x67166507, 0x6403fa00, 0x340f512f,
		984304912, 3005047866, 2874125293, 2152413264,
	}
	var initial [8]uint32
	var d [8]uint32
	for i := 0; i < 8; i++ {
		initial[i] = bits.RotateLeft32(initSeeds[i], -int(count))
		d[i] = initial[i]
	}
	// chosen = [96, 1, 3, 4, 0, 6, 5, 2, 0, 7, 7]
	for i := uint32(0); i < 96; i++ {
		base := ivV1 + i
		n1 := ((d[4] ^ d[0]) & d[1]) ^ d[4]
		n2 := bits.RotateLeft32(d[1], 26) ^ bits.RotateLeft32(d[1], 21) ^ bits.RotateLeft32(d[1], 7)
		n4 := di[base&127] + n1 + n2 + tt[base&63] + d[6]
		n5 := bits.RotateLeft32(d[3], 30) ^ bits.RotateLeft32(d[3], 19) ^ bits.RotateLeft32(d[3], 10)
		n6 := (d[3] & d[5]) | ((d[3] | d[5]) & d[2])
		old := d[7]
		// rotate right by 1 element: d.add(0, d.removeAt(7))
		last := d[7]
		copy(d[1:], d[:7])
		d[0] = last
		d[7] = n5 + n6 + n4
		d[0] = old + n4
	}
	ret := make([]byte, 0, 32)
	for i := 0; i < 8; i++ {
		ret = append(ret, v5BE32(d[i]+initial[i])...)
	}
	folded := v5XOR(ret[:16], ret[16:32])
	return append(folded, v5LE32(v5SumMd5(folded)|0x20)...)
}

// --- V5 XMXOR & AesV3 ---

func v5Xmxor(data, key []byte) []byte {
	n := len(data)
	encoded := make([]int, n)
	for i := 0; i < n; i++ {
		at := (i * 4) & 28
		d0 := int(key[at])
		d1 := int(key[at+1])
		v := int(data[i])
		d2 := (((v << 4) | (v >> 4)) & 255) + d0
		d2 = (^d2) ^ d1
		d2 = (((d2 & 255) << 3) | ((d2 & 255) >> 5)) & 255
		d2 = (d2 + d1) & 255
		d2 = (d2 ^ d0) & 255
		encoded[n-i-1] = (^d2) & 255
	}
	last := encoded[n-1] ^ encoded[n-2]
	first := encoded[0]
	encoded[0] = ((^last) + first) & 255
	encoded[1] = ((encoded[0] ^ encoded[n-1] ^ 254) + encoded[1]) & 255
	encoded[2] = (encoded[2] + ((last - first) ^ ((((encoded[1] << 3) | (encoded[1] >> 5)) & 255)) ^ 2)) & 255
	for i := 0; i < n-4; i++ {
		temp := ((((encoded[i+2] << 3) | (encoded[i+2] >> 5)) & 255)) ^ encoded[i+1] ^ (i + 3)
		encoded[i+3] = ((^temp) + encoded[i+3]) & 255
	}
	encoded[n-1] = encoded[n-1] ^ encoded[n-2]
	sumRest := 0
	for i := 1; i < n; i++ {
		sumRest += encoded[i]
	}
	encoded[0] = ((encoded[0] ^ encoded[1]) + sumRest) & 255
	out := make([]byte, n)
	for i, v := range encoded {
		out[i] = byte(v)
	}
	return out
}

func v5AesV3Encrypt(key, iv, source []byte, ts uint32) []byte {
	word := int(ts & 3)
	box := v5Sbox[word*256 : (word+1)*256]
	cons := [4][4]int{{2, 0, 3, 1}, {1, 3, 2, 0}, {3, 2, 1, 0}, {2, 3, 1, 0}}
	orders := [4][16]int{
		{0, 9, 14, 15, 4, 13, 2, 7, 8, 1, 6, 3, 12, 5, 10, 11},
		{0, 9, 14, 11, 4, 13, 2, 3, 8, 1, 6, 15, 12, 5, 10, 7},
		{0, 9, 14, 3, 4, 13, 2, 15, 8, 1, 6, 11, 12, 5, 10, 7},
		{0, 9, 14, 15, 4, 13, 2, 3, 8, 1, 6, 11, 12, 5, 10, 7},
	}
	initials := [4]int32{-0x444a218e, -0x2b9c72a5, -0x6d5a08c5, -0x76075e37} // 0xbbb5de72, 0xd4638d5b, 0x92a5f73b, 0x89f8a1c9
	con := cons[word]
	order := orders[word]
	initial := initials[word]

	initBytes := v5LE32(uint32(initial))
	rep := make([]byte, 16)
	for i := 0; i < 4; i++ {
		copy(rep[i*4:i*4+4], initBytes)
	}
	xored := v5XOR(rep, key)
	expanded := make([]int, 48)
	for i := 0; i < 16; i++ {
		expanded[i] = int(xored[i])
	}
	rounds := 8
	for i := 4; i < 12; i++ {
		at := 4 * (i - 1)
		a, b, c, d := expanded[at], expanded[at+1], expanded[at+2], expanded[at+3]
		if i&3 == 0 {
			t := (int(initial>>uint(rounds&24)) ^ int(box[b])) & 255
			b = int(box[c])
			c = int(box[d])
			d = int(box[a])
			a = t
		}
		rounds += 2
		expanded[at+4] = a ^ expanded[at-12]
		expanded[at+5] = b ^ expanded[at-11]
		expanded[at+6] = c ^ expanded[at-10]
		expanded[at+7] = d ^ expanded[at-9]
	}
	var keys [12][4]int
	for i := 0; i < 12; i++ {
		for j := 0; j < 4; j++ {
			keys[i][j] = expanded[i*4+j]
		}
	}

	xt := func(x int) int {
		if x&128 != 0 {
			return ((x << 1) ^ 0x1b) & 255
		}
		return (x << 1) & 255
	}

	block := func(val []byte) []byte {
		var rows [4][4]int
		for i := 0; i < 4; i++ {
			for j := 0; j < 4; j++ {
				rows[i][j] = int(val[i*4+j])
			}
		}
		addCon := func(offset int) {
			for i := 0; i < 4; i++ {
				for j := 0; j < 4; j++ {
					rows[i][j] ^= keys[offset+i][con[j]]
				}
			}
		}
		addCon(0)
		for round := 1; round <= 2; round++ {
			for i := 0; i < 4; i++ {
				for j := 0; j < 4; j++ {
					rows[i][j] = int(box[rows[i][j]])
				}
			}
			before := rows
			for i := 0; i < 4; i++ {
				rows[i] = before[con[i]]
			}
			var flat [16]int
			for i := 0; i < 4; i++ {
				for j := 0; j < 4; j++ {
					flat[i*4+j] = rows[i][j]
				}
			}
			for i := 0; i < 16; i++ {
				rows[i/4][i%4] = flat[order[i]]
			}
			if round == 1 {
				for i := 0; i < 4; i++ {
					old := rows[i]
					for j := 0; j < 4; j++ {
						rows[i][j] = old[con[j]]
					}
				}
				for i := 0; i < 4; i++ {
					t := rows[0][i] ^ rows[1][i] ^ rows[2][i] ^ rows[3][i]
					u := rows[0][i]
					rows[0][i] = rows[0][i] ^ t ^ xt(rows[0][i]^rows[1][i])
					rows[1][i] = rows[1][i] ^ t ^ xt(rows[1][i]^rows[2][i])
					rows[2][i] = rows[2][i] ^ t ^ xt(rows[2][i]^rows[3][i])
					rows[3][i] = rows[3][i] ^ t ^ xt(rows[3][i]^u)
				}
			}
			addCon(round * 4)
		}
		for i := 0; i < 4; i++ {
			for j := 0; j < 4; j++ {
				rows[i][j] ^= keys[4+i][j]
			}
		}
		out := make([]byte, 16)
		for i := 0; i < 4; i++ {
			for j := 0; j < 4; j++ {
				out[i*4+j] = byte(rows[i][j])
			}
		}
		return out
	}

	plaintext := make([]byte, 32)
	wire := [8]int{6, 5, 3, 4, 2, 7, 1, 0}
	compact := [8]int{1, 7, 3, 6, 2, 0, 4, 5}
	for i := 0; i < 31; i++ {
		for j := 0; j < 8; j++ {
			plaintext[i] |= byte(((int(source[i*8+j]) >> uint(wire[j])) & 1) << uint(compact[j]))
		}
	}
	plaintext[31] = 1
	first := block(v5XOR(plaintext[:16], iv))
	second := block(v5XOR(plaintext[16:32], first))
	kstream := append(first, second...)

	out := make([]byte, len(source))
	copy(out, source)
	for i := 0; i < 31; i++ {
		for j := 0; j < 8; j++ {
			at := i*8 + j
			out[at] = byte((int(out[at]) & ^(1 << uint(wire[j]))) | (((int(kstream[i]) >> uint(compact[j])) & 1) << uint(wire[j])))
		}
	}
	res := make([]byte, 1+len(out))
	res[0] = kstream[len(kstream)-1]
	copy(res[1:], out)
	return res
}

// --- Helios & MedusaV5 ---

func v5Helios(ts uint32) string {
	randomVal := v5RandU32()
	sum := md5.Sum(append(v5LE32(randomVal), []byte("8662")...))
	ascii := []byte(hex.EncodeToString(sum[:]))
	words := make([]uint64, 4, 40)
	for i := 0; i < 4; i++ {
		words[i] = binary.LittleEndian.Uint64(ascii[i*8 : i*8+8])
	}
	table := make([]uint64, 0, 35)
	table = append(table, words[0])
	b0 := words[0]
	b8 := words[1]
	words = words[2:]
	for i := uint64(0); i < 34; i++ {
		x8 := (bits.RotateLeft64(b8, -8) + b0) ^ i
		words = append(words, x8)
		x8 ^= bits.RotateLeft64(b0, -61)
		table = append(table, x8)
		b0 = x8
		b8 = words[0]
		words = words[1:]
	}
	text := []byte(fmt.Sprintf("%d-%s-8662", ts, v5License))
	padLen := 16 - (len(text) % 16)
	data := make([]byte, len(text)+padLen)
	copy(data, text)
	for i := len(text); i < len(data); i++ {
		data[i] = byte(padLen)
	}
	output := make([]byte, 0, 4+len(data))
	output = append(output, v5LE32(randomVal)...)
	for at := 0; at < len(data); at += 16 {
		a := binary.LittleEndian.Uint64(data[at : at+8])
		b := binary.LittleEndian.Uint64(data[at+8 : at+16])
		for i := 0; i < 34; i++ {
			b = table[i] ^ (a + bits.RotateLeft64(b, -8))
			a = b ^ bits.RotateLeft64(a, -61)
		}
		output = append(output, v5LE64(a)...)
		output = append(output, v5LE64(b)...)
	}
	return base64.StdEncoding.EncodeToString(output)
}

func v5Medusa(queryStr string, body []byte, ts uint32, nowMs int64, who map[string]string) string {
	initV5ProcessState()
	querySm3 := sm3Sum([]byte(queryStr))
	bodyMd5 := make([]byte, 16)
	if body != nil {
		s := md5.Sum(body)
		copy(bodyMd5, s[:])
	}
	f13 := v5HashF13(querySm3, bodyMd5, ts)
	flags, _ := hex.DecodeString("4480000000000000")
	version := who["version_name"]
	brand := who["device_brand"]
	if brand == "" {
		brand = "Redmi"
	}
	devType := who["device_type"]
	osVer := who["os_version"]
	devID := who["device_id"]
	channel := who["channel"]

	envLaunch := int64(v5RandU32()%21) + 100
	envPid := int64(v5RandU32()%2000) + 10001

	deviceInfo := v5Proto(
		v5Field{tag: 1, kind: "sint", ival: 1},
		v5Field{tag: 2, kind: "sint", ival: 2},
		v5Field{tag: 3, kind: "string", sval: "8662"},
		v5Field{tag: 4, kind: "string", sval: devID},
		v5Field{tag: 5, kind: "string", sval: v5DeviceToken},
		v5Field{tag: 6, kind: "string", sval: "!noperm!"},
		v5Field{tag: 7, kind: "sint", ival: -888888},
		v5Field{tag: 8, kind: "sint", ival: -888888},
		v5Field{tag: 9, kind: "sint", ival: 3},
		v5Field{tag: 10, kind: "sint", ival: -888888},
		v5Field{tag: 11, kind: "string", sval: "!notset!"},
		v5Field{tag: 12, kind: "string", sval: "Asia/Shanghai,8"},
		v5Field{tag: 13, kind: "string", sval: "zh_CN"},
		v5Field{tag: 14, kind: "sint", ival: 4},
		v5Field{tag: 16, kind: "float", fval: 0},
		v5Field{tag: 17, kind: "float", fval: 0},
		v5Field{tag: 18, kind: "float", fval: 0},
		v5Field{tag: 19, kind: "float", fval: 0},
		v5Field{tag: 20, kind: "float", fval: 0},
		v5Field{tag: 21, kind: "float", fval: 0},
		v5Field{tag: 22, kind: "string", sval: osVer},
		v5Field{tag: 23, kind: "sint", ival: 41},
		v5Field{tag: 24, kind: "sint", ival: 36},
		v5Field{tag: 25, kind: "sint", ival: v5ProcessStarted},
		v5Field{tag: 26, kind: "sint", ival: v5ProcessStarted},
		v5Field{tag: 27, kind: "sint", ival: v5ProcessStarted},
		v5Field{tag: 28, kind: "sint", ival: nowMs},
		v5Field{tag: 29, kind: "sint", ival: -1},
		v5Field{tag: 30, kind: "string", sval: devType},
		v5Field{tag: 31, kind: "string", sval: brand},
		v5Field{tag: 32, kind: "string", sval: devType},
		v5Field{tag: 33, kind: "string", sval: devType},
		v5Field{tag: 34, kind: "string", sval: brand},
		v5Field{tag: 35, kind: "string", sval: brand},
		v5Field{tag: 36, kind: "string", sval: brand},
		v5Field{tag: 38, kind: "sint", ival: 31},
	)
	env := v5Proto(
		v5Field{tag: 1, kind: "sint", ival: envLaunch},
		v5Field{tag: 2, kind: "sint", ival: 247235599},
		v5Field{tag: 3, kind: "sint", ival: 247235596},
		v5Field{tag: 5, kind: "sint", ival: 7},
		v5Field{tag: 6, kind: "string", sval: "v04.10.03.04-bugfix"},
		v5Field{tag: 7, kind: "sint", ival: envPid},
		v5Field{tag: 8, kind: "string", sval: channel},
		v5Field{tag: 12, kind: "bytes", bval: deviceInfo},
		v5Field{tag: 13, kind: "bytes", bval: v5Proto(
			v5Field{tag: 1, kind: "sint", ival: int64(ts)},
			v5Field{tag: 2, kind: "sint", ival: -2},
			v5Field{tag: 4, kind: "sint", ival: 200},
		)},
		v5Field{tag: 14, kind: "string", sval: version},
	)
	msg := v5Proto(
		v5Field{tag: 1, kind: "bytes", bval: v5Magic},
		v5Field{tag: 2, kind: "sint", ival: 5},
		v5Field{tag: 3, kind: "sint", ival: int64(v5RandU32())},
		v5Field{tag: 4, kind: "string", sval: "8662"},
		v5Field{tag: 5, kind: "string", sval: devID},
		v5Field{tag: 6, kind: "string", sval: v5License},
		v5Field{tag: 7, kind: "string", sval: version},
		v5Field{tag: 8, kind: "string", sval: "v04.10.03-ml-android"},
		v5Field{tag: 9, kind: "sint", ival: 0x040a0300},
		v5Field{tag: 10, kind: "bytes", bval: flags},
		v5Field{tag: 12, kind: "sint", ival: int64(ts)},
		v5Field{tag: 13, kind: "bytes", bval: f13},
		v5Field{tag: 14, kind: "bytes", bval: querySm3[:6]},
		v5Field{tag: 15, kind: "bytes", bval: v5Proto(
			v5Field{tag: 1, kind: "sint", ival: 305},
			v5Field{tag: 2, kind: "sint", ival: 4},
			v5Field{tag: 3, kind: "sint", ival: 694367},
			v5Field{tag: 5, kind: "sint", ival: 1621072674},
		)},
		v5Field{tag: 16, kind: "string", sval: v5DeviceToken},
		v5Field{tag: 17, kind: "sint", ival: int64(ts)},
		v5Field{tag: 20, kind: "string", sval: "none"},
		v5Field{tag: 21, kind: "sint", ival: v5Field21},
		v5Field{tag: 23, kind: "bytes", bval: env},
		v5Field{tag: 24, kind: "string", sval: `{"cmr":16777216,"cmr2":16777216,"un_h":11,"vpn":0,"kd":0,"dyn":"","do":1,"tk":true}`},
	)

	nonce := v5RandU32()
	keyIn := make([]byte, 0, len(v5SignKey)*2+4)
	keyIn = append(keyIn, v5SignKey...)
	keyIn = append(keyIn, v5LE32(nonce)...)
	keyIn = append(keyIn, v5SignKey...)
	hash := sm3Sum(keyIn)

	high := (nonce >> 16) & 255
	seedVal := ^(((high << 11) | (nonce >> 24)) ^ (high >> 5) ^ high)
	seed := v5LE32(seedVal)

	transformed := append(append([]byte{}, flags...), v5Xmxor(msg, hash)...)
	for i, j := 0, len(transformed)-1; i < j; i, j = i+1, j-1 {
		transformed[i], transformed[j] = transformed[j], transformed[i]
	}
	for i := range transformed {
		transformed[i] ^= seed[(^i)&3]
	}
	check := uint32(0x18000001) | ((uint32(querySm3[0]) & 63) << 14) | ((uint32(f13[0]) & 63) << 8)
	packed := make([]byte, 0, 1+4+4+len(transformed)+2)
	packed = append(packed, 0xca)
	packed = append(packed, v5LE32(v5RandU32())...)
	packed = append(packed, v5LE32(check)...)
	packed = append(packed, transformed...)
	packed = append(packed, byte(nonce>>16), byte(nonce>>24))

	aesKey := md5.Sum(v5SignKey[:16])
	aesIV := md5.Sum(v5SignKey[16:32])
	encrypted := v5AesV3Encrypt(aesKey[:], aesIV[:], packed, ts)

	prefix := append(v5LE32(5), v5Magic...)
	tsLE := v5LE32(ts)
	for i := range prefix {
		prefix[i] ^= tsLE[i&3]
	}
	finalBuf := make([]byte, 0, len(prefix)+4+len(encrypted))
	finalBuf = append(finalBuf, prefix...)
	finalBuf = append(finalBuf, byte(nonce), byte(nonce>>8), 0, 1)
	finalBuf = append(finalBuf, encrypted...)
	return base64.StdEncoding.EncodeToString(finalBuf)
}

// V5SignedPlayback represents a fully V5-signed upstream playback request.
type V5SignedPlayback struct {
	URL     string
	Headers map[string]string
}

// SignV5Playback searches a valid branch-12 _rticket within 1024ms and produces X-Khronos / X-Helios / X-Medusa.
func SignV5Playback(baseURL string, params []v5KV, body []byte, nowMs int64) (*V5SignedPlayback, error) {
	if nowMs <= 0 {
		nowMs = time.Now().UnixMilli()
	}
	ts := uint32(nowMs / 1000)
	bodyMd5 := make([]byte, 16)
	if body != nil {
		s := md5.Sum(body)
		copy(bodyMd5, s[:])
	}
	who := make(map[string]string, len(params))
	for _, kv := range params {
		who[kv.K] = kv.V
	}

	for offset := int64(0); offset < 1024; offset++ {
		ticket := nowMs + offset
		withTicket := make([]v5KV, 0, len(params)+1)
		replaced := false
		for _, kv := range params {
			if kv.K == "_rticket" {
				withTicket = append(withTicket, v5KV{K: "_rticket", V: strconv.FormatInt(ticket, 10)})
				replaced = true
			} else {
				withTicket = append(withTicket, kv)
			}
		}
		if !replaced {
			withTicket = append(withTicket, v5KV{K: "_rticket", V: strconv.FormatInt(ticket, 10)})
		}
		qStr := v5EncodeQuery(withTicket)
		qSm3 := sm3Sum([]byte(qStr))
		if (v5IV(qSm3, bodyMd5, ts) & 15) != 12 {
			continue
		}
		headers := map[string]string{
			"x-khronos": strconv.FormatUint(uint64(ts), 10),
			"x-helios":  v5Helios(ts),
			"x-medusa":  v5Medusa(qStr, body, ts, nowMs, who),
		}
		if body != nil && len(body) > 0 {
			s := md5.Sum(body)
			headers["x-ss-stub"] = strings.ToUpper(hex.EncodeToString(s[:]))
		}
		return &V5SignedPlayback{
			URL:     baseURL + "?" + qStr,
			Headers: headers,
		}, nil
	}
	return nil, fmt.Errorf("v5 playback signing failed to find branch-12 ticket")
}
