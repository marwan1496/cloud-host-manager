// Copyright (C) 2026 Marwan Shokry
// SPDX-License-Identifier: AGPL-3.0-only. Additional terms: see NOTICE

package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	"hostpanel/internal/spec"
)

// Every download of PHP, Node.js or Python becomes an image of its own, named
// after its exact version, for example localhost/panel-php:8.2.37-1a2b3c4d-fpm.
// A website names the image it runs, so it can go back to the one before.

const containerfile = "/usr/local/lib/panel/Containerfile.php"

func flavor() string {
	if onApache() {
		return "apache"
	}
	return "fpm"
}

func image(lang, build string) string {
	if lang == "php" {
		build += "-" + flavor()
	}
	return "localhost/panel-" + lang + ":" + build
}

func siteImage(s spec.Site) string { return image(spec.Lang(s.Kind, onApache()), s.Build) }

func baseImage(r spec.Runtime) string {
	if r.Lang == "php" { // the WordPress image is the official PHP image with the usual extensions
		return "docker.io/library/wordpress:php" + r.Version + "-" + flavor()
	}
	return "docker.io/library/" + r.Lang + ":" + r.Version + "-slim"
}

var (
	fetching sync.Map // one download of each image at a time
	reID     = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// runtimeFetch downloads the newest release of a version and returns its name.
func runtimeFetch(ctx context.Context, r spec.Runtime) (any, error) {
	l, _ := fetching.LoadOrStore(r.Lang+r.Version, &sync.Mutex{})
	l.(*sync.Mutex).Lock()
	defer l.(*sync.Mutex).Unlock()
	base := baseImage(r)
	out, err := run(ctx, "", "podman", "pull", "-q", "--retry=3", base)
	if err != nil {
		return nil, err
	}
	lines := strings.Fields(out)
	if len(lines) == 0 || !reID.MatchString(lines[len(lines)-1]) {
		return nil, fmt.Errorf("the download of %s gave an unexpected answer", base)
	}
	id := lines[len(lines)-1]
	envs, err := run(ctx, "", "podman", "image", "inspect", "--format", "{{range .Config.Env}}{{println .}}{{end}}", id)
	if err != nil {
		return nil, err
	}
	release := ""
	for _, e := range strings.Fields(envs) {
		if v, ok := strings.CutPrefix(e, strings.ToUpper(r.Lang)+"_VERSION="); ok {
			release = v
		}
	}
	recipe := ""
	if r.Lang == "php" {
		b, err := os.ReadFile(containerfile)
		if err != nil {
			return nil, err
		}
		recipe = string(b)
	}
	sum := sha256.Sum256([]byte(id + recipe))
	build := release + "-" + hex.EncodeToString(sum[:4])
	if !spec.Build(build) {
		return nil, fmt.Errorf("%s has an unexpected version: %q", base, release)
	}
	img := image(r.Lang, build)
	if _, err := run(ctx, "", "podman", "image", "exists", img); err == nil {
		return map[string]string{"build": build}, nil
	}
	if r.Lang == "php" {
		// one at a time and with low priority, so that websites stay fast
		building.Lock()
		defer building.Unlock()
		if _, err := run(ctx, "", "podman", "image", "exists", img); err == nil { // built while this waited
			return map[string]string{"build": build}, nil
		}
		_, err = run(ctx, "", "nice", "-n", "15", "podman", "build", "-q", "--build-arg", "BASE="+id, "-t", img, "-f", containerfile, filepath.Dir(containerfile))
	} else {
		_, err = run(ctx, "", "podman", "tag", id, img)
	}
	return map[string]string{"build": build}, err
}

var building sync.Mutex

// runtimePrune removes releases that no website needs any more.
func runtimePrune(ctx context.Context, k spec.Keep) (any, error) {
	keep := map[string]bool{}
	for lang, builds := range k {
		for _, b := range builds {
			keep[image(lang, b)] = true
		}
	}
	out, err := run(ctx, "", "podman", "images", "--format", "{{.Repository}}:{{.Tag}}")
	if err != nil {
		return nil, err
	}
	for _, img := range strings.Fields(out) {
		ours := strings.HasPrefix(img, "localhost/panel-php:") || strings.HasPrefix(img, "localhost/panel-node:") || strings.HasPrefix(img, "localhost/panel-python:")
		if ours && !keep[img] {
			run(ctx, "", "podman", "rmi", img) // refuses while a container uses it
		}
	}
	run(ctx, "", "podman", "rmi", "docker.io/library/buildpack-deps:trixie", "docker.io/library/composer:2") // only needed while building
	_, err = run(ctx, "", "podman", "image", "prune", "-f")
	return nil, err
}

// sharedUpdate gets newer releases of what every website shares, and restarts
// only the containers whose software changed.
func sharedUpdate(ctx context.Context, _ struct{}) (any, error) {
	changed := []string{}
	var failed error
	for name, img := range map[string]string{"Nginx for websites": imgNginx, "VS Code": imgEditor, "Webmail": imgWebmail,
		"n8n": imgN8N, "phpMyAdmin": imgPMA, "Adminer": imgAdminer, "DbGate": imgDbGate, "Object cache": imgCache, "MongoDB-type databases": imgFerret, "The engine of MongoDB-type databases": imgDocDB} {
		if onApache() && img == imgNginx {
			continue
		}
		before, err := run(ctx, "", "podman", "image", "inspect", "--format", "{{.Id}}", img)
		if err != nil { // nobody uses it yet
			continue
		}
		if _, err := run(ctx, "", "podman", "pull", "-q", "--retry=3", img); err != nil {
			failed = err
			continue
		}
		after, _ := run(ctx, "", "podman", "image", "inspect", "--format", "{{.Id}}", img)
		if before == after {
			continue
		}
		changed = append(changed, name)
		if img == imgEditor { // the next time someone opens it
			continue
		}
		files, _ := filepath.Glob(quadlets + "/panel-*.container")
		for _, f := range files {
			if b, err := os.ReadFile(f); err == nil && strings.Contains(string(b), "Image="+img+"\n") {
				mu.Lock()
				run(ctx, "", "systemctl", "try-restart", strings.TrimSuffix(filepath.Base(f), ".container")+".service")
				mu.Unlock()
			}
		}
	}
	return map[string][]string{"changed": changed}, failed
}

/* ---- the server's own packages ---- */

const upgradeUnit = "panel-server-update.service"

type pkg struct {
	Name     string `json:"name"`
	From     string `json:"from"`
	To       string `json:"to"`
	Security bool   `json:"security"`
}

var reInst = regexp.MustCompile(`(?m)^Inst (\S+) (?:\[([^\]]*)\] )?\((\S+) ([^)]*)\)`)

func parseUpgrades(out string) []pkg {
	list := []pkg{}
	for _, m := range reInst.FindAllStringSubmatch(out, -1) {
		list = append(list, pkg{m[1], m[2], m[3], strings.Contains(m[4], "-security")})
	}
	return list
}

func serverUpdates(ctx context.Context, in struct {
	Refresh bool `json:"refresh"`
}) (any, error) {
	state, _ := run(ctx, "", "systemctl", "is-active", upgradeUnit)
	state = strings.TrimSpace(state)
	if in.Refresh && state != "active" && state != "activating" {
		if _, err := run(ctx, "", "apt-get", "-q", "-o", "DPkg::Lock::Timeout=120", "-o", "Acquire::Retries=3", "update"); err != nil {
			return nil, err
		}
	}
	out, err := run(ctx, "", "apt-get", "-s", "-o", "Debug::NoLocking=1", "--with-new-pkgs", "upgrade")
	if err != nil && state != "active" && state != "activating" {
		return nil, err
	}
	_, reboot := os.Stat("/var/run/reboot-required")
	planned, _ := os.ReadFile("/run/systemd/shutdown/scheduled")
	when := ""
	for _, l := range strings.Split(string(planned), "\n") {
		if v, ok := strings.CutPrefix(l, "USEC="); ok && len(v) > 6 {
			when = v[:len(v)-6]
		}
	}
	return map[string]any{"packages": parseUpgrades(out), "reboot": reboot == nil, "reboot_at": when, "running": state == "active" || state == "activating", "failed": state == "failed"}, nil
}

// serverUpgrade runs outside the agent, because it may restart the agent.
func serverUpgrade(ctx context.Context, _ struct{}) (any, error) {
	run(ctx, "", "systemctl", "reset-failed", upgradeUnit)
	_, err := run(ctx, "", "systemd-run", "--unit="+upgradeUnit, "--description=Server software update", "--no-block", "--setenv=DEBIAN_FRONTEND=noninteractive",
		"apt-get", "-y", "-q", "-o", "Dpkg::Options::=--force-confdef", "-o", "Dpkg::Options::=--force-confold", "-o", "DPkg::Lock::Timeout=300", "--with-new-pkgs", "upgrade")
	return nil, err
}

type rebootReq struct {
	At string `json:"at"` // "now", "cancel" or a time such as 03:00
}

var reClock = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)

func (r rebootReq) Validate() error {
	if r.At != "now" && r.At != "cancel" && !reClock.MatchString(r.At) {
		return errors.New("choose a time such as 03:00")
	}
	return nil
}

func serverReboot(ctx context.Context, r rebootReq) (any, error) {
	if r.At == "cancel" {
		_, err := run(ctx, "", "shutdown", "-c")
		return nil, err
	}
	at := r.At
	if at == "now" {
		at = "+1" // time for the page to show it
	}
	_, err := run(ctx, "", "shutdown", "-r", at)
	return nil, err
}

// runtimeExists asks the public library whether a version can be downloaded.
func runtimeExists(ctx context.Context, r spec.Runtime) (any, error) {
	out, err := run(ctx, "", "podman", "manifest", "inspect", baseImage(r))
	if err != nil && !strings.Contains(out, "manifest unknown") && !strings.Contains(out, "not found") {
		return nil, err
	}
	return map[string]bool{"exists": err == nil}, nil
}
