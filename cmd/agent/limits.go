// Copyright (C) 2026 Marwan Shokry
// SPDX-License-Identifier: AGPL-3.0-only. Additional terms: see NOTICE

package main

import (
	"context"
	crand "crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math/rand/v2"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"hostpanel/internal/spec"
)

/* ---- disk speed ---- */

const speedFile = stateDir + "/disk-speed.json"

// one measurement at a time, and never during another change to the limits
var speedMu sync.Mutex

func noLimits() bool { return os.Getenv("PANEL_TEST_NO_LIMITS") == "1" }

// speedDisks are the folders whose disks customers use, one for each disk.
// It is empty where the system cannot limit the speed: that needs a real disk
// under the folder, which Docker's and ZFS's own file systems do not show.
func speedDisks() []string {
	b, _ := os.ReadFile("/sys/fs/cgroup/cgroup.controllers")
	if noLimits() || !strings.Contains(" "+strings.TrimSpace(string(b))+" ", " io ") {
		return nil
	}
	var out []string
	seen := map[uint64]bool{}
	for _, dir := range []string{dataRoot, "/var/lib/containers"} {
		var st syscall.Stat_t
		var fs syscall.Statfs_t
		if syscall.Stat(dir, &st) != nil || syscall.Statfs(dir, &fs) != nil || seen[st.Dev] {
			continue
		}
		seen[st.Dev] = true
		major := st.Dev >> 8 & 0xfff
		if major != 0 || fs.Type == 0x9123683e { // Btrfs has no disk number, but systemd finds its disk
			out = append(out, dir)
		} else if dir == dataRoot {
			return nil
		}
	}
	return out
}

// diskLines are the settings of a systemd unit that limit its disk speed.
func diskLines(d spec.DiskLimit, dirs []string) string {
	var b strings.Builder
	for _, dir := range dirs {
		for _, x := range []struct {
			key string
			n   int
		}{{"IOReadBandwidthMax", d.ReadMB * 1000000}, {"IOWriteBandwidthMax", d.WriteMB * 1000000}, {"IOReadIOPSMax", d.ReadOps}, {"IOWriteIOPSMax", d.WriteOps}} {
			value := "infinity" // written out, because leaving the line away keeps the old limit
			if x.n > 0 {
				value = strconv.Itoa(x.n)
			}
			fmt.Fprintf(&b, "%s=%s %s\n", x.key, dir, value)
		}
	}
	return b.String()
}

type speedReq struct {
	Measure bool `json:"measure"`
}

func savedSpeed() spec.DiskSpeed {
	var s spec.DiskSpeed
	if b, err := os.ReadFile(speedFile); err == nil {
		json.Unmarshal(b, &s)
	}
	s.CPUs, s.Limits = runtime.NumCPU(), len(speedDisks()) > 0
	return s
}

// diskSpeed says how fast the server's disk is. Measuring takes 12 seconds
// and keeps the disk busy.
func diskSpeed(ctx context.Context, in speedReq) (any, error) {
	if !in.Measure {
		return savedSpeed(), nil
	}
	if !speedMu.TryLock() {
		return nil, errors.New("the disk is being measured already")
	}
	defer speedMu.Unlock()
	s, err := measureDisk(ctx, dataRoot+"/.disk-test")
	if err != nil {
		return nil, fmt.Errorf("the disk could not be measured: %w", err)
	}
	b, _ := json.Marshal(s)
	if err := writeFile(speedFile, string(b), 0o600); err != nil {
		return nil, err
	}
	mu.Lock()
	defer mu.Unlock()
	if err := serverLimits(ctx); err != nil {
		return nil, err
	}
	return savedSpeed(), nil
}

// measureDisk writes and reads a file past the system's memory, first in one
// long stream and then in small random pieces, three seconds each.
func measureDisk(ctx context.Context, path string) (s spec.DiskSpeed, err error) {
	const block, small, most, each = 1 << 20, 4096, 2 << 30, 3 * time.Second
	var fs syscall.Statfs_t
	if err := syscall.Statfs(dataRoot, &fs); err != nil {
		return s, err
	}
	size := min(int64(most), int64(fs.Bavail)*fs.Bsize/4)
	if size < 64<<20 {
		return s, errors.New("there is too little free space")
	}
	os.Remove(path)
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_EXCL|syscall.O_DIRECT, 0o600)
	if err != nil {
		return s, err
	}
	defer os.Remove(path)
	defer f.Close()
	data := aligned(block)
	crand.Read(data) // some disks are faster with zeros
	stream := func(move func([]byte, int64) (int, error), end int64) (int64, float64, error) {
		start, at := time.Now(), int64(0)
		for at+block <= end && time.Since(start) < each && ctx.Err() == nil {
			if _, err := move(data, at); err != nil {
				return at, 0, err
			}
			at += block
		}
		return at, float64(at) / 1e6 / time.Since(start).Seconds(), ctx.Err()
	}
	wrote, mb, err := stream(f.WriteAt, size)
	if err != nil {
		return s, err
	}
	s.WriteMB = max(1, int(mb))
	if err := f.Sync(); err != nil {
		return s, err
	}
	if _, mb, err = stream(f.ReadAt, wrote); err != nil {
		return s, err
	}
	s.ReadMB = max(1, int(mb))
	random := func(move func([]byte, int64) (int, error)) (int, error) {
		var n atomic.Int64
		var failed atomic.Pointer[error]
		var wg sync.WaitGroup
		start := time.Now()
		for range 16 {
			wg.Go(func() {
				buf := aligned(small)
				copy(buf, data)
				for time.Since(start) < each && ctx.Err() == nil {
					if _, err := move(buf, rand.Int64N(wrote/small)*small); err != nil {
						failed.Store(&err)
						return
					}
					n.Add(1)
				}
			})
		}
		wg.Wait()
		if e := failed.Load(); e != nil {
			return 0, *e
		}
		return max(1, int(float64(n.Load())/time.Since(start).Seconds())), ctx.Err()
	}
	if s.ReadOps, err = random(f.ReadAt); err != nil {
		return s, err
	}
	if s.WriteOps, err = random(f.WriteAt); err != nil {
		return s, err
	}
	now := time.Now()
	s.At = &now
	return s, nil
}

// aligned memory is what reading and writing past the system's memory needs.
func aligned(n int) []byte {
	b := make([]byte, n+4096)
	skip := 4096 - int(uintptr(unsafe.Pointer(&b[0]))&4095)
	return b[skip : skip+n]
}

/* ---- what all customers share ---- */

// serverLimits keeps part of the server for the panel, email and DNS:
// all customers together, and each of the two shared database servers, get a
// limit of their own. The sizes follow the server, also after it got bigger.
func serverLimits(ctx context.Context) error {
	if noLimits() {
		return nil
	}
	mem, cpus := memTotalMB(), runtime.NumCPU()
	if mem == 0 {
		return errors.New("the size of the memory could not be read")
	}
	files := map[string]string{units + "/panel.slice": fmt.Sprintf("[Unit]\nDescription=All hosting accounts together\n\n[Slice]\nMemoryMax=%dM\nMemorySwapMax=0\n", customersMB(mem))}
	speed := savedSpeed()
	part := func(n int) int { return n * 60 / 100 }
	shared := diskLines(spec.DiskLimit{ReadMB: part(speed.ReadMB), WriteMB: part(speed.WriteMB), ReadOps: part(speed.ReadOps), WriteOps: part(speed.WriteOps)}, speedDisks())
	pool := 128 // what MariaDB keeps in memory; the owner may have given it more
	if out, err := sql(ctx, "SELECT @@innodb_buffer_pool_size DIV 1048576;"); err == nil {
		if n, err := strconv.Atoi(strings.TrimSpace(out)); err == nil {
			pool = n
		}
	}
	for unit, mb := range map[string]int{"mariadb": max(mem*40/100, 512, pool*3/2+512), pgUnit(): max(mem*25/100, 512)} {
		// one query that needs too much memory must not take the whole server program down with it
		files[units+"/"+unit+".service.d/limits.conf"] = fmt.Sprintf("[Service]\nCPUQuota=%d%%\nMemoryMax=%dM\nOOMPolicy=continue\n%s", max(75, cpus*75), mb, shared)
	}
	changed := false
	for f, body := range files {
		if old, _ := os.ReadFile(f); string(old) == body {
			continue
		}
		changed = true
		if err := os.MkdirAll(f[:strings.LastIndexByte(f, '/')], 0o755); err != nil {
			return err
		}
		if err := writeFile(f, body, 0o644); err != nil {
			return err
		}
	}
	if !changed {
		return nil
	}
	_, err := run(ctx, "", "systemctl", "daemon-reload")
	return err
}

// customersMB is the memory for all customers together: all but a quarter,
// which is at least 512 MB and at most 4 GB.
func customersMB(total int) int { return total - min(max(total/4, 512), 4096) }

func memTotalMB() int {
	b, _ := os.ReadFile("/proc/meminfo")
	for _, l := range strings.Split(string(b), "\n") {
		var kb int
		if n, _ := fmt.Sscanf(l, "MemTotal: %d", &kb); n == 1 {
			return kb >> 10
		}
	}
	return 0
}

/* ---- the databases of one customer in the shared servers ---- */

// Each database login may open 30 connections, and a query may run for two
// minutes. Backups and restores are not held to that.
const (
	mysqlLimits = "WITH MAX_USER_CONNECTIONS 30 MAX_STATEMENT_TIME 120"
	pgTimeout   = "SET statement_timeout = '120s'"
)

func fullMark(user string) string { return stateDir + "/full/" + user }

func isFull(user string) bool { _, err := os.Stat(fullMark(user)); return err == nil }

// mysqlRights are what a login may do in its database. When the storage of the
// package is full it can still read, change and delete, but not add.
func mysqlRights(user string) string {
	if isFull(user) {
		return "SELECT, UPDATE, DELETE, DROP, EXECUTE, SHOW VIEW, LOCK TABLES"
	}
	return "ALL"
}

func pgRights(user string) string {
	if isFull(user) {
		return "SET default_transaction_read_only = on"
	}
	return "RESET default_transaction_read_only"
}

// databaseLimits gives every database login of an account its limits, and
// takes or gives back the right to add data when full changed.
func databaseLimits(ctx context.Context, user string, full bool) error {
	was := isFull(user)
	if full && !was {
		if err := writeFile(fullMark(user), "", 0o600); err != nil {
			return err
		}
	} else if !full && was {
		if err := os.Remove(fullMark(user)); err != nil {
			return err
		}
	}
	fail := func(err error) error { // the next try must do it again
		if full && !was {
			os.Remove(fullMark(user))
		} else if !full && was {
			writeFile(fullMark(user), "", 0o600)
		}
		return err
	}
	names, err := sql(ctx, fmt.Sprintf("SELECT user FROM mysql.user WHERE host='localhost' AND user LIKE '%s\\_%%';", user))
	if err != nil {
		return fail(err)
	}
	var q strings.Builder
	for _, n := range strings.Fields(names) {
		if !spec.DBName(n) || n == user+"_panel" {
			continue
		}
		fmt.Fprintf(&q, "ALTER USER '%s'@'localhost' %s;\n", n, mysqlLimits)
		if full != was {
			q.WriteString(mysqlGrant(user, n))
		}
	}
	if q.Len() > 0 {
		if _, err := sql(ctx, q.String()); err != nil {
			return fail(err)
		}
	}
	roles, err := pg(ctx, "postgres", fmt.Sprintf("SELECT rolname FROM pg_roles WHERE rolname LIKE '%s\\_%%';", user))
	if err != nil {
		return fail(err)
	}
	var p strings.Builder
	for _, n := range strings.Fields(roles) {
		if !spec.DBName(n) || n == user+"_panel" || n == user+"_restore" {
			continue
		}
		fmt.Fprintf(&p, "ALTER ROLE %[1]s %[2]s;\nALTER ROLE %[1]s %[3]s;\n", n, pgTimeout, pgRights(user))
		if full != was { // open connections keep the old setting
			fmt.Fprintf(&p, "SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE usename='%s';\n", n)
		}
	}
	if p.Len() > 0 {
		if _, err := pg(ctx, "postgres", p.String()); err != nil {
			return fail(err)
		}
	}
	if full != was {
		// phpMyAdmin has a login of its own; opening it again makes a new one
		t := spec.Tool{Username: user, Kind: "mysql"}
		run(ctx, "", "systemctl", "stop", toolUnit(t)+".service")
		toolLogin(ctx, t)
		for _, n := range strings.Fields(names) { // open connections keep the old rights
			if spec.DBName(n) {
				sql(ctx, fmt.Sprintf("KILL USER '%s'@'localhost';", n))
			}
		}
	}
	return nil
}

// mysqlGrant replaces the rights a login has in its own database.
func mysqlGrant(user, db string) string {
	return fmt.Sprintf("GRANT ALL ON `%[1]s`.* TO '%[2]s'@'localhost';\nREVOKE ALL ON `%[1]s`.* FROM '%[2]s'@'localhost';\nGRANT %[3]s ON `%[1]s`.* TO '%[2]s'@'localhost';\n", grantName(db), db, mysqlRights(user))
}

// refreshFull lets MariaDB count the tables of full accounts again. It does so
// by itself after a change, but sometimes before deleted rows are really gone,
// and the account would then stay full.
func refreshFull(ctx context.Context) {
	marks, _ := os.ReadDir(stateDir + "/full")
	for _, m := range marks {
		if !spec.Username(m.Name()) {
			continue
		}
		q, err := sql(ctx, fmt.Sprintf("SELECT CONCAT('ANALYZE NO_WRITE_TO_BINLOG TABLE `', table_schema, '`.`', table_name, '`;') FROM information_schema.tables WHERE table_schema LIKE '%s\\_%%' AND engine='InnoDB' AND table_name REGEXP '^[A-Za-z0-9_$-]+$';", m.Name()))
		if err == nil && q != "" {
			_, err = sql(ctx, q)
		}
		if err != nil { // a table may just have been deleted
			log.Printf("counting the tables of %s: %v", m.Name(), err)
		}
	}
}

// databaseSizes adds up the MySQL and PostgreSQL databases of each account:
// the size of the tables, the same number the database's own page shows.
func databaseSizes(ctx context.Context) (map[string]int64, error) {
	out := map[string]int64{}
	add := func(list string) {
		for _, l := range strings.Split(list, "\n") {
			name, n, _ := strings.Cut(strings.TrimSpace(l), "\t")
			if user, _, ok := strings.Cut(name, "_"); ok && spec.DBName(name) {
				b, _ := strconv.ParseInt(n, 10, 64)
				out[user] += b
			}
		}
	}
	refreshFull(ctx)
	m, err := sql(ctx, "SELECT table_schema, CAST(SUM(COALESCE(data_length,0)+COALESCE(index_length,0)) AS UNSIGNED) FROM information_schema.tables WHERE table_schema LIKE '%\\_%' AND table_schema NOT IN ('information_schema','performance_schema') GROUP BY 1;")
	if err != nil {
		return nil, err
	}
	add(m)
	p, err := pg(ctx, "postgres", "SELECT datname, pg_database_size(oid) FROM pg_database WHERE NOT datistemplate AND datname LIKE '%\\_%';")
	if err != nil {
		return nil, err
	}
	add(p)
	return out, nil
}

// accountStorage applies what is left for files and whether databases may grow.
func accountStorage(ctx context.Context, s spec.Storage) (any, error) {
	if _, _, err := lookup(s.Username); err != nil {
		return nil, err
	}
	setQuota(ctx, s.Username, s.FilesMB())
	return nil, databaseLimits(ctx, s.Username, s.Full)
}

func startLimits() {
	mu.Lock()
	defer mu.Unlock()
	if err := serverLimits(context.Background()); err != nil {
		log.Printf("limits of the server: %v", err)
	}
}
