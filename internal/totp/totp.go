// Copyright (C) 2026 Marwan Shokry
// SPDX-License-Identifier: AGPL-3.0-only. Additional terms: see NOTICE

// Package totp makes the six-digit codes of authenticator apps (RFC 6238).
package totp

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"fmt"
	"strings"
	"time"
)

var b32 = base32.StdEncoding.WithPadding(base32.NoPadding)

func Secret() string {
	b := make([]byte, 20)
	rand.Read(b)
	return b32.EncodeToString(b)
}

func Code(secret string, step int64) string {
	k, _ := b32.DecodeString(secret)
	m := hmac.New(sha1.New, k)
	binary.Write(m, binary.BigEndian, step)
	s := m.Sum(nil)
	o := s[19] & 15
	return fmt.Sprintf("%06d", (binary.BigEndian.Uint32(s[o:o+4])&0x7fffffff)%1000000)
}

// Match returns the time step a code belongs to. The caller must refuse steps
// it has seen before, so that each code works once.
func Match(secret, code string) (int64, bool) {
	now := time.Now().Unix() / 30
	for s := now - 1; s <= now+1; s++ {
		if subtle.ConstantTimeCompare([]byte(Code(secret, s)), []byte(strings.TrimSpace(code))) == 1 {
			return s, true
		}
	}
	return 0, false
}
