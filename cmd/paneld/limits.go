// Copyright (C) 2026 Marwan Shokry
// SPDX-License-Identifier: AGPL-3.0-only. Additional terms: see NOTICE

package main

import (
	"context"
	"fmt"
	"log"
	"math"
	"strconv"
	"time"

	"hostpanel/internal/spec"
)

/* ---- disk speed ---- */

// How a package limits the speed of the disk.
const (
	diskAuto = "auto" // estimated from the server's own speed
	diskOwn  = "own"
	diskNone = "none"
)

// estimate is a fair speed for a package: the same part of the disk as it has
// of the processors, but never less than a tenth or more than half.
func estimate(s spec.DiskSpeed, cpuPct int) spec.DiskLimit {
	if s.At == nil || s.CPUs == 0 {
		return spec.DiskLimit{}
	}
	part := min(0.5, max(0.1, float64(cpuPct)/float64(s.CPUs*100)))
	of := func(n, least int) int { return max(least, tidyNumber(float64(n)*part)) }
	return spec.DiskLimit{ReadMB: of(s.ReadMB, 10), WriteMB: of(s.WriteMB, 10), ReadOps: of(s.ReadOps, 200), WriteOps: of(s.WriteOps, 200)}
}

// tidyNumber keeps two digits: 1234 becomes 1200.
func tidyNumber(x float64) int {
	if x < 100 {
		return int(math.Round(x))
	}
	p := math.Pow(10, math.Floor(math.Log10(x))-1)
	return int(math.Round(x/p) * p)
}

// disk is the speed the accounts of a package get.
func (p plan) disk(s spec.DiskSpeed) spec.DiskLimit {
	switch p.DiskMode {
	case diskNone:
		return spec.DiskLimit{}
	case diskOwn:
		return spec.DiskLimit{ReadMB: p.DiskMBs, WriteMB: p.DiskMBs, ReadOps: p.DiskOps, WriteOps: p.DiskOps}
	}
	return estimate(s, p.CPUPct)
}

func (a *app) speed(ctx context.Context) (spec.DiskSpeed, error) {
	var s spec.DiskSpeed
	err := a.call(ctx, "disk.speed", map[string]bool{"measure": false}, &s)
	return s, err
}

// getDisk is the server's speed, and the estimate for a package with this
// much processor.
func (a *app) getDisk(r *req) (any, error) {
	s, err := a.speed(r.Context())
	if err != nil {
		return nil, err
	}
	cpu, _ := strconv.Atoi(r.URL.Query().Get("cpu"))
	return map[string]any{"limits": s.Limits, "at": s.At, "server": s.DiskLimit, "estimate": estimate(s, cpu)}, nil
}

func (a *app) measureDisk(r *req) (any, error) { return nil, a.newSpeed(r.Context()) }

// newSpeed measures the disk and gives every account its part of the result.
func (a *app) newSpeed(ctx context.Context) error {
	if err := a.call(ctx, "disk.speed", map[string]bool{"measure": true}, nil); err != nil {
		return err
	}
	return a.applyAccounts(ctx)
}

// firstSpeed measures a new server by itself, once the installation and its
// downloads no longer keep the disk busy.
func (a *app) firstSpeed(ctx context.Context) {
	time.Sleep(10 * time.Minute)
	s, err := a.speed(ctx)
	if err == nil && s.Limits && s.At == nil {
		err = a.newSpeed(ctx)
	}
	if err != nil {
		log.Printf("disk speed: %v", err)
	}
}

// applyAccounts gives every hosting account the limits of its package again.
func (a *app) applyAccounts(ctx context.Context) error {
	us, err := rows[user](ctx, a.db, "select "+userCols+"where u.role='customer' order by u.id")
	if err != nil {
		return err
	}
	var first error
	for _, u := range us {
		if err := a.applyAccount(ctx, u); err != nil && first == nil {
			first = fmt.Errorf("%s: %w", u.Username, err)
		}
	}
	return first
}

/* ---- the default package ---- */

// defaultKey is the setting with the default package. Each reseller has one
// of their own.
func defaultKey(u user) string {
	if u.Role == "reseller" {
		return fmt.Sprint("default_plan:", u.ID)
	}
	return "default_plan"
}

func (a *app) setDefaultPlan(r *req) (any, error) {
	p, err := a.usablePlan(r, r.id("plan"))
	if err != nil {
		return nil, errDenied
	}
	r.detail = p.Name
	return nil, a.set(r.Context(), defaultKey(r.me), fmt.Sprint(p.ID))
}

// firstPlan gives a new server a package to start with, sized for the server.
// It is made once: whoever deletes it does not get it back.
func (a *app) firstPlan(ctx context.Context) {
	for ; a.setting(ctx, "first_plan") == ""; time.Sleep(10 * time.Second) {
		var n int
		if err := a.db.QueryRow(ctx, `select count(*) from plans`).Scan(&n); err != nil {
			continue
		}
		if n == 0 {
			var s spec.Status
			if err := a.call(ctx, "server.status", struct{}{}, &s); err != nil {
				continue // the agent may still be starting
			}
			mem := int(s.MemTotal>>20) / 4 / 256 * 256
			disk := int(s.DiskTotal>>30) / 5
			if _, err := a.db.Exec(ctx, `with p as (insert into plans(name,mem_mb,cpu_pct,max_sites,max_mailboxes,max_databases,disk_mb,mail_mb) values('Standard',$1,100,3,10,3,$2,$3) returning id)
			 insert into settings select 'default_plan',id::text from p on conflict (key) do update set value=excluded.value`,
				min(2048, max(512, mem)), min(10, max(2, disk))*1024, min(5, max(1, disk/2))*1024); err != nil {
				log.Printf("first package: %v", err)
				continue
			}
		}
		if err := a.set(ctx, "first_plan", "1"); err != nil {
			log.Printf("first package: %v", err)
		}
	}
}
