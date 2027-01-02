package authsvc

// totp.go — RFC 6238 TOTP, zero dependencies (M2.14, mpn 的 totp 吸纳).
//
// House rule beats library: TECH_STACK pre-approved deps for xterm/monaco,
// not for a 60-line HMAC routine. Base32 + HMAC-SHA1 + dynamic truncation +
// a ±1 step window (30s clock skew tolerance). The User model carried
// TOTPSecretEnc since Phase 1 with no consumer — this is it. The "Enc"
// half of the name is aspirational: there's no envelope key infrastructure
// yet, so the base32 secret sits in the column as-is (the DB already holds
// argon2 hashes; self-hosted panels do exactly this — 1Panel included).

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"time"
)

// ErrOTPREquired: credentials were good, the second factor is missing.
// The login handler answers 200 {otp_required: true} — no session yet.
var ErrOTPREquired = errors.New("otp required")

const (
	totpPeriod    = 30 * time.Second
	totpDigits    = 6
	totpWindow    = 1 // ±1 step = 30s skew tolerance
	totpSecretLen = 20
)

const base32Alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567"

// base32Decode is RFC 4648 without padding; case-insensitive.
func base32Decode(s string) ([]byte, error) {
	s = strings.ToUpper(strings.TrimSpace(s))
	s = strings.TrimRight(s, "=")
	if s == "" {
		return nil, errors.New("empty secret")
	}
	acc, bits := 0, 0
	var out []byte
	for _, r := range s {
		idx := strings.IndexRune(base32Alphabet, r)
		if idx < 0 {
			return nil, fmt.Errorf("bad base32 rune %q", r)
		}
		acc = (acc << 5) | idx
		bits += 5
		if bits >= 8 {
			bits -= 8
			out = append(out, byte(acc>>bits))
		}
	}
	return out, nil
}

// base32Encode renders bytes for the otpauth URL.
func base32Encode(data []byte) string {
	var sb strings.Builder
	acc, bits := 0, 0
	for _, b := range data {
		acc = (acc << 8) | int(b)
		bits += 8
		for bits >= 5 {
			bits -= 5
			sb.WriteByte(base32Alphabet[(acc>>bits)&0x1f])
		}
	}
	if bits > 0 {
		sb.WriteByte(base32Alphabet[(acc<<(5-bits))&0x1f])
	}
	return sb.String()
}

// NewTOTPSecret: 20 random bytes → base32 (the 160-bit standard).
func NewTOTPSecret() (string, error) {
	raw := make([]byte, totpSecretLen)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return base32Encode(raw), nil
}

// TOTPProvisionURL is the otpauth:// URI the authenticator apps parse.
func TOTPProvisionURL(account, secret string) string {
	return fmt.Sprintf("otpauth://totp/Vesper:%s?secret=%s&issuer=Vesper&digits=%d&period=%d",
		account, secret, totpDigits, int(totpPeriod.Seconds()))
}

// totpAt computes the code for a given counter step.
func totpAt(key []byte, step int64) (string, error) {
	buf := make([]byte, 8)
	binary.BigEndian.PutUint64(buf, uint64(step))
	mac := hmac.New(sha1.New, key)
	if _, err := mac.Write(buf); err != nil {
		return "", err
	}
	sum := mac.Sum(nil)
	off := sum[len(sum)-1] & 0x0f
	code := (int(sum[off])&0x7f)<<24 | int(sum[off+1])<<16 | int(sum[off+2])<<8 | int(sum[off+3])
	code &= 0x7fffffff
	// RFC 6238 §5.3: decimal MODULO 10^digits — not a bitwise AND with
	// 999999 (the two differ; the AND was a copy of the mask line above).
	code %= 1000000
	return fmt.Sprintf("%06d", code), nil
}

// TOTPNow is the current window's code.
func TOTPNow(secret string) (string, error) {
	key, err := base32Decode(secret)
	if err != nil {
		return "", err
	}
	step := time.Now().Unix() / int64(totpPeriod.Seconds())
	return totpAt(key, step)
}

// VerifyTOTP accepts the code from the current or an adjacent window.
func VerifyTOTP(secret, code string) (bool, error) {
	key, err := base32Decode(secret)
	if err != nil {
		return false, err
	}
	code = strings.TrimSpace(code)
	if len(code) != totpDigits {
		return false, nil
	}
	step := time.Now().Unix() / int64(totpPeriod.Seconds())
	for d := int64(-totpWindow); d <= totpWindow; d++ {
		want, err := totpAt(key, step+d)
		if err != nil {
			return false, err
		}
		if hmac.Equal([]byte(want), []byte(code)) {
			return true, nil
		}
	}
	return false, nil
}