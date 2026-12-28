// Copyright (C) 2026 Marwan Shokry
// SPDX-License-Identifier: AGPL-3.0-only. Additional terms: see NOTICE

package main

import (
	"testing"
	"time"

	"hostpanel/internal/spec"
)

func TestDiskSpeed(t *testing.T) {
	now := time.Now()
	s := spec.DiskSpeed{DiskLimit: spec.DiskLimit{ReadMB: 1000, WriteMB: 480, ReadOps: 49380, WriteOps: 1200}, CPUs: 4, At: &now}
	for _, x := range []struct {
		name string
		p    plan
		s    spec.DiskSpeed
		want spec.DiskLimit
	}{
		{"one of four processors is a quarter", plan{DiskMode: "auto", CPUPct: 100}, s, spec.DiskLimit{ReadMB: 250, WriteMB: 120, ReadOps: 12000, WriteOps: 300}},
		{"never more than half", plan{DiskMode: "auto", CPUPct: 400}, s, spec.DiskLimit{ReadMB: 500, WriteMB: 240, ReadOps: 25000, WriteOps: 600}},
		{"never less than a tenth, or than a site needs", plan{DiskMode: "auto", CPUPct: 10}, s, spec.DiskLimit{ReadMB: 100, WriteMB: 48, ReadOps: 4900, WriteOps: 200}},
		{"no limit before the disk is measured", plan{DiskMode: "auto", CPUPct: 100}, spec.DiskSpeed{CPUs: 4}, spec.DiskLimit{}},
		{"own numbers", plan{DiskMode: "own", DiskMBs: 80, DiskOps: 900}, s, spec.DiskLimit{ReadMB: 80, WriteMB: 80, ReadOps: 900, WriteOps: 900}},
		{"none", plan{DiskMode: "none", DiskMBs: 80, CPUPct: 100}, s, spec.DiskLimit{}},
	} {
		if got := x.p.disk(x.s); got != x.want {
			t.Errorf("%s: got %+v, want %+v", x.name, got, x.want)
		}
	}
}

func TestFilesNeverUnlimitedByAccident(t *testing.T) {
	for _, x := range []struct{ limit, dbs, want int }{{0, 500, 0}, {1000, 300, 700}, {1000, 1000, 1}, {1000, 5000, 1}} {
		if got := (spec.Storage{LimitMB: x.limit, DatabasesMB: x.dbs}).FilesMB(); got != x.want {
			t.Errorf("limit %d with %d of databases: got %d, want %d", x.limit, x.dbs, got, x.want)
		}
	}
}
