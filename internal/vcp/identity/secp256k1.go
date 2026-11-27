package identity

import (
	"crypto/elliptic"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"strings"

	"golang.org/x/crypto/sha3"
)

var (
	theCurve *secp256k1Curve

	// secp256k1 parameters
	secp256k1P, _  = new(big.Int).SetString("FFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFEFFFFFC2F", 16)
	secp256k1N, _  = new(big.Int).SetString("FFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFEBAAEDCE6AF48A03BBFD25E8CD0364141", 16)
	secp256k1B, _  = new(big.Int).SetString("0000000000000000000000000000000000000000000000000000000000000007", 16)
	secp256k1Gx, _ = new(big.Int).SetString("79BE667EF9DCBBAC55A06295CE870B07029BFCDB2DCE28D959F2815B16F81798", 16)
	secp256k1Gy, _ = new(big.Int).SetString("483ADA7726A3C4655DA4FBFC0E1108A8FD17B448A68554199C47D08FFB10D4B8", 16)
)

type secp256k1Curve struct {
	params *elliptic.CurveParams
}

func init() {
	theCurve = &secp256k1Curve{
		params: &elliptic.CurveParams{
			P:       secp256k1P,
			N:       secp256k1N,
			B:       secp256k1B,
			Gx:      secp256k1Gx,
			Gy:      secp256k1Gy,
			BitSize: 256,
			Name:    "secp256k1",
		},
	}
}

func (c *secp256k1Curve) Params() *elliptic.CurveParams {
	return c.params
}

func modP(val *big.Int) *big.Int {
	val.Mod(val, secp256k1P)
	if val.Sign() < 0 {
		val.Add(val, secp256k1P)
	}
	return val
}

// IsOnCurve returns true if (x,y) satisfies y^2 = x^3 + 7 (mod p).
func (c *secp256k1Curve) IsOnCurve(x, y *big.Int) bool {
	if x.Sign() < 0 || x.Cmp(secp256k1P) >= 0 || y.Sign() < 0 || y.Cmp(secp256k1P) >= 0 {
		return false
	}
	// y^2 mod p
	y2 := modP(new(big.Int).Exp(y, big.NewInt(2), secp256k1P))

	// x^3 + 7 mod p
	x3 := new(big.Int).Exp(x, big.NewInt(3), secp256k1P)
	x3p7 := modP(new(big.Int).Add(x3, secp256k1B))

	return y2.Cmp(x3p7) == 0
}

// affineFromJacobian converts Jacobian (x, y, z) to Affine (x', y').
func (c *secp256k1Curve) affineFromJacobian(x, y, z *big.Int) (*big.Int, *big.Int) {
	if z.Sign() == 0 {
		return new(big.Int), new(big.Int)
	}
	zinv := new(big.Int).ModInverse(z, secp256k1P)
	zinv2 := modP(new(big.Int).Exp(zinv, big.NewInt(2), secp256k1P))
	zinv3 := modP(new(big.Int).Mul(zinv2, zinv))

	ax := modP(new(big.Int).Mul(x, zinv2))
	ay := modP(new(big.Int).Mul(y, zinv3))

	return ax, ay
}

// doubleJacobian doubles a point in Jacobian coordinates.
// Formula (a=0):
// S = 4*X*Y^2
// M = 3*X^2
// X3 = M^2 - 2*S
// Y3 = M*(S - X3) - 8*Y^4
// Z3 = 2*Y*Z
func (c *secp256k1Curve) doubleJacobian(x, y, z *big.Int) (*big.Int, *big.Int, *big.Int) {
	if z.Sign() == 0 || y.Sign() == 0 {
		return new(big.Int), new(big.Int), new(big.Int)
	}

	y2 := modP(new(big.Int).Exp(y, big.NewInt(2), secp256k1P))
	s := modP(new(big.Int).Mul(x, y2))
	s.Mul(s, big.NewInt(4))
	modP(s)

	x2 := modP(new(big.Int).Exp(x, big.NewInt(2), secp256k1P))
	m := modP(new(big.Int).Mul(x2, big.NewInt(3)))

	x3 := new(big.Int).Exp(m, big.NewInt(2), secp256k1P)
	x3.Sub(x3, new(big.Int).Mul(s, big.NewInt(2)))
	modP(x3)

	y3 := new(big.Int).Sub(s, x3)
	y3.Mul(y3, m)
	y4 := modP(new(big.Int).Exp(y2, big.NewInt(2), secp256k1P))
	eightY4 := new(big.Int).Mul(y4, big.NewInt(8))
	y3.Sub(y3, eightY4)
	modP(y3)

	z3 := new(big.Int).Mul(y, z)
	z3.Mul(z3, big.NewInt(2))
	modP(z3)

	return x3, y3, z3
}

// addJacobian adds two Jacobian points (x1, y1, z1) and (x2, y2, z2).
// Standard formula:
// U1 = X1 * Z2^2, U2 = X2 * Z1^2
// S1 = Y1 * Z2^3, S2 = Y2 * Z1^3
// H = U2 - U1, R = S2 - S1
// X3 = R^2 - H^3 - 2 * U1 * H^2
// Y3 = R * (U1 * H^2 - X3) - S1 * H^3
// Z3 = Z1 * Z2 * H
func (c *secp256k1Curve) addJacobian(x1, y1, z1, x2, y2, z2 *big.Int) (*big.Int, *big.Int, *big.Int) {
	if z1.Sign() == 0 {
		return new(big.Int).Set(x2), new(big.Int).Set(y2), new(big.Int).Set(z2)
	}
	if z2.Sign() == 0 {
		return new(big.Int).Set(x1), new(big.Int).Set(y1), new(big.Int).Set(z1)
	}

	z1z1 := modP(new(big.Int).Exp(z1, big.NewInt(2), secp256k1P))
	z2z2 := modP(new(big.Int).Exp(z2, big.NewInt(2), secp256k1P))

	u1 := modP(new(big.Int).Mul(x1, z2z2))
	u2 := modP(new(big.Int).Mul(x2, z1z1))

	s1 := new(big.Int).Mul(y1, z2)
	s1.Mul(s1, z2z2)
	modP(s1)

	s2 := new(big.Int).Mul(y2, z1)
	s2.Mul(s2, z1z1)
	modP(s2)

	if u1.Cmp(u2) == 0 {
		if s1.Cmp(s2) == 0 {
			return c.doubleJacobian(x1, y1, z1)
		}
		// Point + (-Point) = Infinity
		return new(big.Int), new(big.Int), new(big.Int)
	}

	h := modP(new(big.Int).Sub(u2, u1))
	h2 := modP(new(big.Int).Exp(h, big.NewInt(2), secp256k1P))
	h3 := modP(new(big.Int).Mul(h, h2))

	r := modP(new(big.Int).Sub(s2, s1))
	r2 := modP(new(big.Int).Exp(r, big.NewInt(2), secp256k1P))

	u1h2 := modP(new(big.Int).Mul(u1, h2))

	// X3 = R^2 - H^3 - 2 * U1 * H^2
	x3 := new(big.Int).Sub(r2, h3)
	x3.Sub(x3, new(big.Int).Mul(u1h2, big.NewInt(2)))
	modP(x3)

	// Y3 = R * (U1 * H^2 - X3) - S1 * H^3
	y3 := new(big.Int).Sub(u1h2, x3)
	y3.Mul(y3, r)
	s1h3 := new(big.Int).Mul(s1, h3)
	y3.Sub(y3, s1h3)
	modP(y3)

	// Z3 = Z1 * Z2 * H
	z3 := new(big.Int).Mul(z1, z2)
	z3.Mul(z3, h)
	modP(z3)

	return x3, y3, z3
}

func (c *secp256k1Curve) Add(x1, y1, x2, y2 *big.Int) (*big.Int, *big.Int) {
	z1 := big.NewInt(1)
	z2 := big.NewInt(1)
	if x1.Sign() == 0 && y1.Sign() == 0 {
		z1 = big.NewInt(0)
	}
	if x2.Sign() == 0 && y2.Sign() == 0 {
		z2 = big.NewInt(0)
	}
	x3, y3, z3 := c.addJacobian(x1, y1, z1, x2, y2, z2)
	return c.affineFromJacobian(x3, y3, z3)
}

func (c *secp256k1Curve) Double(x1, y1 *big.Int) (*big.Int, *big.Int) {
	z1 := big.NewInt(1)
	if x1.Sign() == 0 && y1.Sign() == 0 {
		z1 = big.NewInt(0)
	}
	x3, y3, z3 := c.doubleJacobian(x1, y1, z1)
	return c.affineFromJacobian(x3, y3, z3)
}

func (c *secp256k1Curve) ScalarMult(Bx, By *big.Int, k []byte) (*big.Int, *big.Int) {
	kBig := new(big.Int).SetBytes(k)
	if kBig.Sign() == 0 {
		return new(big.Int), new(big.Int)
	}

	x := new(big.Int)
	y := new(big.Int)
	z := new(big.Int)

	bx := new(big.Int).Set(Bx)
	by := new(big.Int).Set(By)
	bz := big.NewInt(1)

	for i := kBig.BitLen() - 1; i >= 0; i-- {
		x, y, z = c.doubleJacobian(x, y, z)
		if kBig.Bit(i) == 1 {
			x, y, z = c.addJacobian(x, y, z, bx, by, bz)
		}
	}
	return c.affineFromJacobian(x, y, z)
}

func (c *secp256k1Curve) ScalarBaseMult(k []byte) (*big.Int, *big.Int) {
	return c.ScalarMult(secp256k1Gx, secp256k1Gy, k)
}

// S256 returns the secp256k1 elliptic curve.
func S256() elliptic.Curve {
	return theCurve
}

// Keccak256 calculates the legacy Keccak-256 hash.
func Keccak256(data ...[]byte) []byte {
	h := sha3.NewLegacyKeccak256()
	for _, b := range data {
		h.Write(b)
	}
	return h.Sum(nil)
}

// PrivateKeyToPublicKey calculates the uncompressed 65-byte public key.
func PrivateKeyToPublicKey(privKey []byte) ([]byte, error) {
	if len(privKey) != 32 {
		return nil, errors.New("private key must be exactly 32 bytes")
	}
	k := new(big.Int).SetBytes(privKey)
	if k.Sign() <= 0 || k.Cmp(theCurve.params.N) >= 0 {
		return nil, errors.New("private key out of valid secp256k1 range")
	}
	x, y := theCurve.ScalarBaseMult(privKey)
	pub := make([]byte, 65)
	pub[0] = 0x04
	x.FillBytes(pub[1:33])
	y.FillBytes(pub[33:65])
	return pub, nil
}

// PublicKeyToAddress derives the Ethereum-style checksum address (EIP-55).
func PublicKeyToAddress(pubKey []byte) (string, error) {
	var pubPayload []byte
	switch len(pubKey) {
	case 65:
		if pubKey[0] != 0x04 {
			return "", errors.New("invalid uncompressed public key prefix")
		}
		pubPayload = pubKey[1:]
	case 64:
		pubPayload = pubKey
	default:
		return "", errors.New("public key must be 64 or 65 bytes")
	}

	hash := Keccak256(pubPayload)
	rawAddress := hash[12:32] // Last 20 bytes

	return toChecksumAddress(rawAddress), nil
}

// PrivateKeyToAddress calculates the EIP-55 address directly from private key.
func PrivateKeyToAddress(privKey []byte) (string, error) {
	pub, err := PrivateKeyToPublicKey(privKey)
	if err != nil {
		return "", err
	}
	return PublicKeyToAddress(pub)
}

func toChecksumAddress(addrBytes []byte) string {
	hexAddr := strings.ToLower(hex.EncodeToString(addrBytes))
	hash := hex.EncodeToString(Keccak256([]byte(hexAddr)))

	var sb strings.Builder
	sb.WriteString("0x")
	for i := 0; i < len(hexAddr); i++ {
		c := hexAddr[i]
		if c >= '0' && c <= '9' {
			sb.WriteByte(c)
		} else {
			nibble := hash[i]
			if nibble >= '8' {
				sb.WriteByte(c - 32) // uppercase
			} else {
				sb.WriteByte(c)
			}
		}
	}
	return sb.String()
}

// GenerateRandomPrivateKey generates a cryptographically secure 32-byte private key.
func GenerateRandomPrivateKey() ([]byte, error) {
	for {
		key := make([]byte, 32)
		if _, err := rand.Read(key); err != nil {
			return nil, fmt.Errorf("failed to read secure random: %w", err)
		}
		k := new(big.Int).SetBytes(key)
		if k.Sign() > 0 && k.Cmp(theCurve.params.N) < 0 {
			return key, nil
		}
	}
}

// Zeroize explicitly wipes sensitive byte slices.
func Zeroize(b []byte) {
	for i := range b {
		b[i] = 0
	}
}
