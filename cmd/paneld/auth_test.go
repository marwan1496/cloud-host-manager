// Copyright (C) 2026 Marwan Shokry
// SPDX-License-Identifier: AGPL-3.0-only. Additional terms: see NOTICE

package main

import "testing"

func TestLimiter(t *testing.T) {
	var l limiter
	for range 9 {
		l.fail("ip:a", "user:owner")
	}
	if l.blocked("ip:a", "user:owner") {
		t.Fatal("blocked too early")
	}
	l.fail("ip:a", "user:owner")
	if !l.blocked("ip:a") || l.blocked("ip:b", "user:owner") {
		t.Fatal("ten failures must block their address and no other")
	}
	l.forgive("ip:a")
	if l.blocked("ip:a") {
		t.Fatal("a right password must not count")
	}
	for range 90 {
		l.fail("user:owner")
	}
	if !l.blocked("user:owner") {
		t.Fatal("a username must block after 100 failures")
	}
}
