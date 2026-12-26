// Copyright (C) 2026 Marwan Shokry
// SPDX-License-Identifier: AGPL-3.0-only. Additional terms: see NOTICE

package main

import (
	"context"
	"os"
	"strings"

	"hostpanel/internal/spec"
)

// dnsApply replaces a whole zone in one step.
func dnsApply(ctx context.Context, z spec.Zone) (any, error) {
	f := stateDir + "/zone.tmp"
	if err := os.WriteFile(f, []byte(z.File()), 0o600); err != nil {
		return nil, err
	}
	defer os.Remove(f)
	if _, err := run(ctx, "", "pdnsutil", "zone", "load", z.Domain, f); err != nil {
		return nil, err
	}
	run(ctx, "", "pdns_control", "purge", z.Domain+"$")
	return nil, nil
}

func dnsDelete(ctx context.Context, d domainReq) (any, error) {
	out, err := run(ctx, "", "pdnsutil", "zone", "delete", d.Domain)
	if err != nil && strings.Contains(strings.ToLower(out), "no such") {
		err = nil
	}
	run(ctx, "", "pdns_control", "purge", d.Domain+"$")
	return nil, err
}

type addon struct {
	Key       string `json:"key"`
	Installed bool   `json:"installed"`
	Running   bool   `json:"running"`
}

// addonsStatus reports which supported add-ons are present on this server.
func addonsStatus(ctx context.Context, _ struct{}) (any, error) {
	out := []addon{}
	for _, a := range [][3]string{{"imunify360", "/usr/bin/imunify360-agent", "imunify360"}, {"jetbackup", "/usr/local/jetapps/usr/bin/jetbackup5", "jetbackup5d"}} {
		_, err := os.Stat(a[1])
		st, _ := run(ctx, "", "systemctl", "is-active", a[2])
		out = append(out, addon{a[0], err == nil, strings.TrimSpace(st) == "active"})
	}
	return out, nil
}
