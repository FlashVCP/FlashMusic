package edgemedia

import (
	"bytes"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	"vcp/pkg/edgemediacrypto"
)

const (
	OriginKeyWrapProtocol        = "vcp-origin-key-wrap-v1"
	OriginKeyWrapSuite           = "HPKE-v1-0020-0001-0003"
	originKeyWrapContextDomain   = "vcp.origin.key-wrap.context.v1"
	originKeyWrapSignatureDomain = "vcp.origin.key-wrap.signature.v1"
	originKeyWrapHPKEInfo        = "vcp.origin.key-wrap.hpke.v1"
)

var ErrOriginKeyWrapInvalid = errors.New("VCP_ORIGIN_KEY_WRAP_INVALID")

var originKeyWrapContextFields = []string{
	"protocol", "suite", "issuerId", "signingKeyId", "authorityDomainId", "environment", "regionEpoch", "originSessionId", "intentFingerprint", "mediaId", "assetVersion", "renditionId", "profile", "codec", "contentKeyId", "keyVersion", "entitlementDigest", "publicationDigest", "transportBindingDigest", "deviceId", "deviceKeyHash", "deviceEncryptionKeyHash", "registrationVersion", "deviceRevocationVersion", "consumerId", "consumerGeneration", "issuedAt", "expiresAt",
}

func originKeyWrapHash(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }

func ValidateOriginKeyWrapContext(m map[string]any) string {
	if m == nil || !exact(m, originKeyWrapContextFields) {
		return ErrOriginKeyWrapInvalid.Error()
	}
	if m["protocol"] != OriginKeyWrapProtocol || m["suite"] != OriginKeyWrapSuite || !meshEnvironment(m["environment"]) {
		return ErrOriginKeyWrapInvalid.Error()
	}
	for _, field := range []string{"issuerId", "signingKeyId", "authorityDomainId", "originSessionId", "mediaId", "assetVersion", "contentKeyId", "deviceId", "consumerId"} {
		if !originRef(text(m[field])) {
			return ErrOriginKeyWrapInvalid.Error()
		}
	}
	if text(m["renditionId"]) != text(m["assetVersion"])+"/"+text(m["profile"]) || (m["profile"] != "full" && m["profile"] != "preview") || (m["codec"] != "h264" && m["codec"] != "hevc") {
		return ErrOriginKeyWrapInvalid.Error()
	}
	if text(m["regionEpoch"]) == "0" || text(m["keyVersion"]) == "0" || text(m["registrationVersion"]) == "0" || text(m["consumerGeneration"]) == "0" || !originDecimal(text(m["regionEpoch"]), 9007199254740991) || !originDecimal(text(m["keyVersion"]), 9007199254740991) || !originDecimal(text(m["registrationVersion"]), 9007199254740991) || !originDecimal(text(m["consumerGeneration"]), 9007199254740991) || !originDecimal(text(m["deviceRevocationVersion"]), 9007199254740991) {
		return ErrOriginKeyWrapInvalid.Error()
	}
	for _, field := range []string{"intentFingerprint", "entitlementDigest", "publicationDigest", "transportBindingDigest", "deviceKeyHash", "deviceEncryptionKeyHash"} {
		if !originHash(text(m[field])) {
			return ErrOriginKeyWrapInvalid.Error()
		}
	}
	start, a := originDate(text(m["issuedAt"]))
	end, b := originDate(text(m["expiresAt"]))
	if !a || !b || !start.Before(end) || end.Sub(start) > 15*time.Minute {
		return ErrOriginKeyWrapInvalid.Error()
	}
	return ""
}

func ValidateOriginKeyWrap(m map[string]any) string {
	if m == nil || !exact(m, []string{"context", "enc", "ciphertext"}) {
		return ErrOriginKeyWrapInvalid.Error()
	}
	context, ok := m["context"].(map[string]any)
	if !ok || ValidateOriginKeyWrapContext(context) != "" {
		return ErrOriginKeyWrapInvalid.Error()
	}
	if !originB64(text(m["enc"]), 32) {
		return ErrOriginKeyWrapInvalid.Error()
	}
	if !originB64(text(m["ciphertext"]), 32) {
		return ErrOriginKeyWrapInvalid.Error()
	}
	return ""
}

func CanonicalOriginKeyWrapContext(raw []byte) (string, error) {
	m, err := uniqueJSONObject(raw, 16*1024)
	if err != nil || ValidateOriginKeyWrapContext(m) != "" {
		return "", ErrOriginKeyWrapInvalid
	}
	values := []any{originKeyWrapContextDomain}
	for _, field := range originKeyWrapContextFields {
		values = append(values, m[field])
	}
	encoded, err := json.Marshal(values)
	if err != nil {
		return "", ErrOriginKeyWrapInvalid
	}
	return string(encoded), nil
}

func CanonicalOriginKeyWrap(raw []byte) (string, error) {
	m, err := uniqueJSONObject(raw, 16*1024)
	if err != nil || ValidateOriginKeyWrap(m) != "" {
		return "", ErrOriginKeyWrapInvalid
	}
	contextRaw, err := json.Marshal(m["context"])
	if err != nil {
		return "", ErrOriginKeyWrapInvalid
	}
	contextCanonical, err := CanonicalOriginKeyWrapContext(contextRaw)
	if err != nil {
		return "", ErrOriginKeyWrapInvalid
	}
	encoded, err := json.Marshal([]any{originKeyWrapSignatureDomain, contextCanonical, m["enc"], m["ciphertext"]})
	if err != nil {
		return "", ErrOriginKeyWrapInvalid
	}
	return string(encoded), nil
}

func originKeyWrapCurrent(m map[string]any, now func() time.Time) bool {
	if now == nil {
		return false
	}
	start, a := originDate(text(m["issuedAt"]))
	end, b := originDate(text(m["expiresAt"]))
	if !a || !b {
		return false
	}
	n := now().UTC().UnixMilli()
	return n >= start.UnixMilli() && n < end.UnixMilli()
}

func SealOriginContentKey(contextRaw, recipientX25519Public, ck16 []byte, issuerEd25519Private ed25519.PrivateKey, now func() time.Time) (wrap []byte, signature string, err error) {
	contextCanonical, err := CanonicalOriginKeyWrapContext(contextRaw)
	if err != nil || len(recipientX25519Public) != 32 || len(ck16) != 16 || len(issuerEd25519Private) != ed25519.PrivateKeySize || !originKeyWrapCurrent(mustOriginKeyWrapObject(contextRaw), now) {
		return nil, "", ErrOriginKeyWrapInvalid
	}
	derived := ed25519.NewKeyFromSeed(issuerEd25519Private[:ed25519.SeedSize])
	defer clear(derived)
	if !bytes.Equal(derived, issuerEd25519Private) || ValidateOriginSessionSigningKey(issuerEd25519Private[ed25519.SeedSize:]) != nil {
		return nil, "", ErrOriginKeyWrapInvalid
	}
	context, err := uniqueJSONObject(contextRaw, 16*1024)
	if err != nil || originKeyWrapHash(recipientX25519Public) != text(context["deviceEncryptionKeyHash"]) {
		return nil, "", ErrOriginKeyWrapInvalid
	}
	ck := bytes.Clone(ck16)
	defer clear(ck)
	enc, ciphertext, err := edgemediacrypto.SealMeshHPKE(recipientX25519Public, []byte(originKeyWrapHPKEInfo), []byte(contextCanonical), ck)
	if err != nil {
		return nil, "", ErrOriginKeyWrapInvalid
	}
	obj := map[string]any{"context": context, "enc": base64.RawURLEncoding.EncodeToString(enc), "ciphertext": base64.RawURLEncoding.EncodeToString(ciphertext)}
	wrap, err = json.Marshal(obj)
	if err != nil {
		return nil, "", ErrOriginKeyWrapInvalid
	}
	canonical, err := CanonicalOriginKeyWrap(wrap)
	if err != nil || !originKeyWrapCurrent(context, now) {
		return nil, "", ErrOriginKeyWrapInvalid
	}
	sig := ed25519.Sign(issuerEd25519Private, []byte(canonical))
	return wrap, base64.RawURLEncoding.EncodeToString(sig), nil
}

func mustOriginKeyWrapObject(raw []byte) map[string]any {
	m, _ := uniqueJSONObject(raw, 16*1024)
	return m
}

func OpenOriginContentKey(wrapRaw []byte, signature string, expectedContextRaw, recipientX25519Private []byte, issuerEd25519Public ed25519.PublicKey, now func() time.Time) ([]byte, error) {
	canonical, err := CanonicalOriginKeyWrap(wrapRaw)
	if err != nil || len(recipientX25519Private) != 32 || len(issuerEd25519Public) != ed25519.PublicKeySize || ValidateOriginSessionSigningKey(issuerEd25519Public) != nil {
		return nil, ErrOriginKeyWrapInvalid
	}
	m, err := uniqueJSONObject(wrapRaw, 16*1024)
	if err != nil {
		return nil, ErrOriginKeyWrapInvalid
	}
	contextRaw, err := json.Marshal(m["context"])
	if err != nil {
		return nil, ErrOriginKeyWrapInvalid
	}
	aad, err := CanonicalOriginKeyWrapContext(contextRaw)
	if err != nil {
		return nil, ErrOriginKeyWrapInvalid
	}
	expected, err := CanonicalOriginKeyWrapContext(expectedContextRaw)
	if err != nil || aad != expected {
		return nil, ErrOriginKeyWrapInvalid
	}
	context, ok := m["context"].(map[string]any)
	if !ok || !originKeyWrapCurrent(context, now) {
		return nil, ErrOriginKeyWrapInvalid
	}
	sig, sigErr := base64.RawURLEncoding.Strict().DecodeString(signature)
	if sigErr != nil || len(sig) != ed25519.SignatureSize || base64.RawURLEncoding.EncodeToString(sig) != signature || !ed25519.Verify(issuerEd25519Public, []byte(canonical), sig) {
		return nil, ErrOriginKeyWrapInvalid
	}
	private := bytes.Clone(recipientX25519Private)
	defer clear(private)
	recipient, err := ecdh.X25519().NewPrivateKey(private)
	if err != nil || originKeyWrapHash(recipient.PublicKey().Bytes()) != text(context["deviceEncryptionKeyHash"]) {
		return nil, ErrOriginKeyWrapInvalid
	}
	enc, encErr := base64.RawURLEncoding.Strict().DecodeString(text(m["enc"]))
	ciphertext, ctErr := base64.RawURLEncoding.Strict().DecodeString(text(m["ciphertext"]))
	if encErr != nil || ctErr != nil {
		return nil, ErrOriginKeyWrapInvalid
	}
	ck, err := edgemediacrypto.OpenMeshHPKE(private, enc, []byte(originKeyWrapHPKEInfo), []byte(aad), ciphertext)
	if err != nil || len(ck) != 16 || !originKeyWrapCurrent(context, now) {
		clear(ck)
		return nil, ErrOriginKeyWrapInvalid
	}
	return ck, nil
}
