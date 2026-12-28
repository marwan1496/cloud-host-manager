// Copyright (C) 2026 Marwan Shokry
// SPDX-License-Identifier: AGPL-3.0-only. Additional terms: see NOTICE

package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"

	"hostpanel/internal/spec"
)

func accountApply(ctx context.Context, a spec.Account) (any, error) {
	marker := stateDir + "/accounts/" + a.Username
	if _, err := os.Stat(marker); err != nil {
		if _, err := user.Lookup(a.Username); err == nil {
			return nil, errors.New("this username is already used by the system")
		}
		if _, err := user.LookupGroup(a.Username); err == nil {
			return nil, errors.New("this username is already used by the system")
		}
		home := filepath.Join(dataRoot, a.Username)
		if _, err := run(ctx, "", "useradd", "--user-group", "--no-create-home", "--home-dir", home, "--shell", "/usr/sbin/nologin", a.Username); err != nil {
			return nil, err
		}
		if err := writeFile(marker, "", 0o600); err != nil {
			return nil, err
		}
		// owned by root, so a customer cannot plant links beside their sites
		if err := os.MkdirAll(home, 0o711); err != nil {
			return nil, err
		}
	}
	slice := fmt.Sprintf(`[Unit]
Description=Limits for hosting account %s

[Slice]
MemoryMax=%dM
MemorySwapMax=0
CPUQuota=%d%%
TasksMax=512
%s`, a.Username, a.MemMB, a.CPUPct, diskLines(a.Disk, speedDisks()))
	network := fmt.Sprintf(`[Network]
NetworkName=panel-%s
Options=isolate=strict
`, a.Username)
	if err := writeFile(units+"/panel-"+a.Username+".slice", slice, 0o644); err != nil {
		return nil, err
	}
	if err := writeFile(quadlets+"/panel-"+a.Username+".network", network, 0o644); err != nil {
		return nil, err
	}
	if _, err := run(ctx, "", "systemctl", "daemon-reload"); err != nil {
		return nil, err
	}
	if _, err := accountStorage(ctx, a.Storage); err != nil {
		return nil, err
	}
	if _, err := os.Stat(mongoKey(a.Username)); err == nil {
		if !a.Suspended {
			return nil, mongoStart(ctx, a.Username)
		}
		mongoStop(ctx, a.Username)
	}
	if a.Suspended {
		for _, k := range []string{"mysql", "postgres", "mongo"} {
			run(ctx, "", "systemctl", "stop", toolUnit(spec.Tool{Username: a.Username, Kind: k})+".service")
		}
	}
	return nil, nil
}

type named struct {
	Username string `json:"username"`
}

func accountDelete(ctx context.Context, in named) (any, error) {
	if _, _, err := lookup(in.Username); err != nil {
		return nil, err
	}
	mongoStop(ctx, in.Username)
	os.Remove(mongoKey(in.Username))
	os.Remove(mongoKey(in.Username) + ".env")
	for _, k := range []string{"mysql", "postgres", "mongo"} {
		t := spec.Tool{Username: in.Username, Kind: k}
		run(ctx, "", "systemctl", "stop", toolUnit(t)+".service")
		os.Remove(quadlets + "/" + toolUnit(t) + ".container")
		os.RemoveAll(stateDir + "/tools/" + toolUnit(t))
		toolLogin(ctx, t)
	}
	left, _ := filepath.Glob(quadlets + "/panel-" + in.Username + "-*.container")
	if len(left) > 0 {
		return nil, errors.New("delete the account's websites first")
	}
	run(ctx, "", "systemctl", "stop", "panel-"+in.Username+"-network.service")
	run(ctx, "", "podman", "network", "rm", "-f", "panel-"+in.Username)
	os.Remove(quadlets + "/panel-" + in.Username + ".network")
	os.Remove(units + "/panel-" + in.Username + ".slice")
	if err := os.RemoveAll(filepath.Join(dataRoot, in.Username)); err != nil {
		return nil, err
	}
	if _, err := run(ctx, "", "userdel", in.Username); err != nil {
		return nil, err
	}
	os.Remove(stateDir + "/accounts/" + in.Username)
	os.Remove(fullMark(in.Username))
	_, err := run(ctx, "", "systemctl", "daemon-reload")
	return nil, err
}

// pgUnit is the PostgreSQL that customers use; its name holds the version.
func pgUnit() string {
	m, _ := filepath.Glob("/etc/postgresql/*/customers")
	if len(m) == 0 {
		return "postgresql"
	}
	return "postgresql@" + filepath.Base(filepath.Dir(m[len(m)-1])) + "-customers"
}

func serverStatus(ctx context.Context, _ struct{}) (any, error) {
	var s spec.Status
	s.Hostname, _ = os.Hostname()
	s.CPUs = runtime.NumCPU()
	if b, err := os.ReadFile("/proc/loadavg"); err == nil {
		fmt.Sscan(string(b), &s.Load)
	}
	if b, err := os.ReadFile("/proc/uptime"); err == nil {
		fmt.Sscan(string(b), &s.UptimeSec)
	}
	if f, err := os.Open("/proc/meminfo"); err == nil {
		defer f.Close()
		var avail uint64
		for sc := bufio.NewScanner(f); sc.Scan(); {
			var k string
			var v uint64
			fmt.Sscan(sc.Text(), &k, &v)
			switch k {
			case "MemTotal:":
				s.MemTotal = v << 10
			case "MemAvailable:":
				avail = v << 10
			}
		}
		s.MemUsed = s.MemTotal - avail
	}
	var fs syscall.Statfs_t
	if syscall.Statfs(dataRoot, &fs) == nil {
		s.DiskTotal = fs.Blocks * uint64(fs.Bsize)
		s.DiskUsed = s.DiskTotal - fs.Bfree*uint64(fs.Bsize)
	}
	counters(&s)
	for _, x := range [][2]string{{"Web server", web.service}, {"MariaDB", "mariadb"}, {"PostgreSQL", pgUnit()}, {"Email sending", "postfix"}, {"Email inboxes", "dovecot"}, {"Spam filter", "rspamd"}, {"Webmail", "panel-webmail"}, {"DNS", "pdns"}} {
		out, _ := run(ctx, "", "systemctl", "is-active", x[1])
		s.Services = append(s.Services, spec.Service{Name: x[0], Active: strings.TrimSpace(out) == "active"})
	}
	return s, nil
}
