// Copyright (C) 2026 Marwan Shokry
// SPDX-License-Identifier: AGPL-3.0-only. Additional terms: see NOTICE

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"hostpanel/internal/spec"
)

/* What may run beside a website: a Redis-type cache of its own (Valkey) and
   background workers. They stop with the website, and share its limits. */

func cacheDir(s spec.Site) string {
	return filepath.Join(dataRoot, s.Username, fmt.Sprintf(".cache-%d", s.ID))
}

func workerFile(s spec.Site, w spec.Worker) string {
	return fmt.Sprintf("%s/workers/%d-%d.sh", stateDir, s.ID, w.ID)
}

// redisEnv tells the website where its cache is.
func redisEnv(s spec.Site) string {
	if !s.Redis {
		return ""
	}
	h := s.Unit() + "-cache"
	return "Environment=REDIS_HOST=" + h + " REDIS_PORT=6379 REDIS_URL=redis://" + h + ":6379\n"
}

// sideUnits returns the containers that run beside a website.
func sideUnits(s spec.Site, uid, gid int) map[string]string {
	out := map[string]string{}
	main := s.Unit()
	part := "PartOf=" + main + ".service\nAfter=" + main + ".service\n"
	net := fmt.Sprintf("Network=panel-%s.network", s.Username)
	if s.Redis {
		conf := "cache-keep.conf"
		if s.Kind == "wordpress" {
			conf = "cache-drop.conf"
		}
		out[main+"-cache"] = fmt.Sprintf(`[Unit]
Description=%[1]s-cache for %[2]s
StartLimitIntervalSec=0
%[3]s
[Container]
ContainerName=%[1]s-cache
Image=%[4]s
Entrypoint=valkey-server
Exec=/cache.conf
User=%[7]d
Group=%[8]d
%[9]s
Volume=%[10]s:/data
Volume=%[5]s/%[6]s:/cache.conf:ro
Tmpfs=/tmp:mode=1777
ReadOnly=true
DropCapability=all
NoNewPrivileges=true
Pull=missing
%[11]s
[Service]
Slice=panel-%[12]s.slice
TimeoutStartSec=300
Restart=always
RestartSec=3

[Install]
WantedBy=multi-user.target
`, main, s.Domain, part, imgCache, stateDir, conf, uid, gid, net, cacheDir(s), devExtra(), s.Username)
	}
	ro := ""
	if s.ReadOnly {
		ro = ":ro"
	}
	for _, w := range s.Workers {
		name := fmt.Sprintf("%s-w%d", main, w.ID)
		extra := "Volume=" + workerFile(s, w) + ":/worker.sh:ro\nEntrypoint=sh\nStopTimeout=30\n"
		if spec.Lang(s.Kind, onApache()) == "php" {
			extra += "Volume=" + stateDir + "/php.ini:/usr/local/etc/php/conf.d/panel.ini:ro\n"
		}
		out[name] = unitFile(s, uid, gid, name, siteImage(s), "/worker.sh", part, net+"\nVolume="+siteDir(s)+":/site"+ro, extra,
			"Restart=always\nRestartSec=5\n\n[Install]\nWantedBy=multi-user.target\n")
	}
	return out
}

// WordPress only keeps what it can make again. Other websites may keep a queue
// there, so that is written to disk, and only what has an end date is dropped
// when the memory is full.
const (
	cacheConf = "bind 0.0.0.0\nprotected-mode no\ndir /data\nsave \"\"\nmaxmemory 64mb\n"
	cacheKeep = cacheConf + "appendonly yes\nmaxmemory-policy volatile-lru\n"
	cacheDrop = cacheConf + "appendonly no\nmaxmemory-policy allkeys-lru\n"
)

var reSide = regexp.MustCompile(`-(cache|w[0-9]+)\.container$`)

// applySide writes the files of what runs beside a website and removes what
// should not run any more. The caller reloads systemd and then starts them.
func applySide(ctx context.Context, s spec.Site, uid, gid int) ([]string, error) {
	want := map[string]string{}
	if !s.Suspended {
		want = sideUnits(s, uid, gid)
	}
	files, _ := filepath.Glob(quadlets + "/" + s.Unit() + "-*.container")
	for _, f := range files {
		name := strings.TrimSuffix(filepath.Base(f), ".container")
		if _, ok := want[name]; !ok && reSide.MatchString(f) {
			run(ctx, "", "systemctl", "stop", name+".service")
			run(ctx, "", "systemctl", "reset-failed", name+".service")
			os.Remove(f)
		}
	}
	keep := map[string]bool{}
	for _, w := range s.Workers {
		keep[workerFile(s, w)] = true
		if err := os.MkdirAll(stateDir+"/workers", 0o711); err != nil {
			return nil, err
		}
		if err := writeFile(workerFile(s, w), w.Command+"\n", 0o440); err != nil {
			return nil, err
		}
		if err := os.Chown(workerFile(s, w), 0, gid); err != nil {
			return nil, err
		}
	}
	old, _ := filepath.Glob(fmt.Sprintf("%s/workers/%d-*.sh", stateDir, s.ID))
	for _, f := range old {
		if !keep[f] {
			os.Remove(f)
		}
	}
	if s.Redis {
		if err := needImage(ctx, imgCache); err != nil {
			return nil, err
		}
		if err := os.Mkdir(cacheDir(s), 0o700); err == nil {
			err = os.Lchown(cacheDir(s), uid, gid)
			if err != nil {
				return nil, err
			}
		} else if !errors.Is(err, os.ErrExist) {
			return nil, err
		}
	} else if err := os.RemoveAll(cacheDir(s)); err != nil {
		return nil, err
	}
	names := []string{}
	for name, body := range want {
		if err := writeFile(quadlets+"/"+name+".container", body, 0o644); err != nil {
			return nil, err
		}
		names = append(names, name)
	}
	return names, nil
}

// startSide starts them. One that fails must not take the website down.
func startSide(ctx context.Context, names []string) {
	for _, n := range names {
		run(ctx, "", "systemctl", "restart", "--no-block", n+".service")
	}
}

type workerReq struct {
	Site spec.Site `json:"site"`
	ID   int64     `json:"id"` // 0 is the cache
}

func (w workerReq) Validate() error {
	if w.ID < 0 {
		return errors.New("invalid worker")
	}
	return w.Site.Validate()
}

// sideState says how a worker, or the cache, is doing.
func sideState(ctx context.Context, in workerReq) (any, error) {
	unit := in.Site.Unit() + "-cache"
	if in.ID > 0 {
		unit = fmt.Sprintf("%s-w%d", in.Site.Unit(), in.ID)
	}
	out, _ := run(ctx, "", "systemctl", "show", unit+".service", "--timestamp=unix", "--value", "-p", "ActiveState", "-p", "NRestarts", "-p", "ActiveEnterTimestamp")
	st := strings.Split(strings.TrimSpace(out), "\n")
	logs, _ := run(ctx, "", "journalctl", "-u", unit+".service", "-t", unit, "-n", "200", "--no-pager", "-o", "short-iso")
	return map[string]any{"state": st, "logs": strings.ToValidUTF8(logs, "?")}, nil
}

/* ---- WordPress uses the cache through a plugin ---- */

const wpCachePlugin = "/usr/local/lib/panel/redis-cache"

const wpCacheScript = `<?php
$on = ($argv[1] ?? '') === 'on';
$cfg = '/site/public/wp-config.php'; $c = '/site/public/wp-content'; $drop = "$c/object-cache.php"; $dir = "$c/plugins/redis-cache";
$start = '/* object cache, set by the panel */'; $end = '/* end of object cache */';
if (!is_file($cfg) || !is_dir($c)) { fwrite(STDERR, 'WordPress was not found in the public folder'); exit(1); }
$ours = !file_exists($drop) || str_contains((string) file_get_contents($drop, false, null, 0, 2000), 'Redis Object Cache');
if (!$on) { if ($ours && file_exists($drop)) unlink($drop); exit(0); }
if (!$ours) { fwrite(STDERR, 'another plugin already gives this website an object cache; turn it off there first'); exit(1); }
if (!is_dir($dir)) {
  $it = new RecursiveIteratorIterator(new RecursiveDirectoryIterator('/plugin', FilesystemIterator::SKIP_DOTS), RecursiveIteratorIterator::SELF_FIRST);
  mkdir($dir, 0750, true);
  foreach ($it as $f) { $to = $dir . '/' . $it->getSubPathname(); $f->isDir() ? mkdir($to, 0750) : copy($f->getPathname(), $to); }
}
$t = file_get_contents($cfg);
if (!str_contains($t, $start)) {
  // A cache that is gone comes back empty, so WordPress can work without it
  // meanwhile. One that is only slow still has old data, so that is an error.
  $add = $start . <<<'P'

if (getenv('REDIS_HOST') && (($panel_c = @fsockopen(getenv('REDIS_HOST'), 6379, $panel_n, $panel_m, 1)) || $panel_n === 110)) {
  define('WP_REDIS_HOST', getenv('REDIS_HOST'));
  define('WP_REDIS_TIMEOUT', 1);
  define('WP_REDIS_READ_TIMEOUT', 1);
  if ($panel_c) { fclose($panel_c); }
} else { define('WP_REDIS_DISABLED', true); }

P . $end . "\n";
  $n = preg_replace('/^(<\?php[^\n]*\n)/', '$1' . str_replace(['\\', '$'], ['\\\\', '\$'], $add), $t, 1, $k);
  if (!$k || file_put_contents($cfg, $n) === false) { fwrite(STDERR, 'cannot change wp-config.php'); exit(1); }
  sleep(4); // PHP may use the old wp-config.php from its memory for 2 seconds
}
if (!copy("$dir/includes/object-cache.php", $drop)) { fwrite(STDERR, 'cannot write object-cache.php'); exit(1); }
`

// wpCache connects WordPress to its cache, or disconnects it.
func wpCache(ctx context.Context, s spec.Site) (any, error) {
	uid, gid, err := lookup(s.Username)
	if err != nil {
		return nil, err
	}
	if s.Kind != "wordpress" {
		return nil, errors.New("this is not a WordPress website")
	}
	script := stateDir + "/wp-cache.php"
	if err := writeFile(script, wpCacheScript, 0o644); err != nil {
		return nil, err
	}
	vols := []string{siteDir(s) + ":/site", script + ":/run.php:ro", wpCachePlugin + ":/plugin:ro"}
	if !s.Redis {
		_, err := inside(ctx, s, uid, gid, siteImage(s), "php", vols, "/run.php", "off")
		if err == nil {
			wp(ctx, s, siteDir(s), uid, gid, "plugin", "deactivate", "redis-cache")
		}
		return nil, err
	}
	if out, err := inside(ctx, s, uid, gid, siteImage(s), "php", vols, "/run.php", "on"); err != nil {
		return nil, errors.New(strings.TrimSpace(out))
	}
	_, err = wp(ctx, s, siteDir(s), uid, gid, "plugin", "activate", "redis-cache")
	return nil, err
}

func sideRestart(ctx context.Context, in workerReq) (any, error) {
	if in.Site.Suspended {
		return nil, errors.New("this website is off")
	}
	for _, w := range in.Site.Workers {
		if w.ID == in.ID {
			_, err := run(ctx, "", "systemctl", "restart", fmt.Sprintf("%s-w%d.service", in.Site.Unit(), w.ID))
			return nil, err
		}
	}
	return nil, errors.New("this worker is off")
}
