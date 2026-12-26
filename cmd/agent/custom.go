// Copyright (C) 2026 Marwan Shokry
// SPDX-License-Identifier: AGPL-3.0-only. Additional terms: see NOTICE

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"hostpanel/internal/spec"
)

/* A customer may replace the settings of the web server inside their own
   container. They edit a file in their website's folder. The panel tests it,
   keeps a copy that only the server can change, and runs on that copy. */

func confFile() string {
	if onApache() {
		return "web-server/apache.conf"
	}
	return "web-server/nginx.conf"
}

func customConf(s spec.Site) string { return fmt.Sprintf("%s/custom/%d.conf", stateDir, s.ID) }

// standardConf is the panel's own settings file for a website type.
func standardConf(s spec.Site) (string, error) {
	switch {
	case onApache() && s.Kind == "static":
		return "apache-static.conf", nil
	case onApache() && spec.Lang(s.Kind, true) == "php":
		return "apache-php.conf", nil
	case onApache():
		return "", errors.New("on an Apache server this works for PHP, WordPress, Laravel and static websites")
	case s.Kind == "node" || s.Kind == "python" || s.Kind == "n8n":
		return "nginx-app.conf", nil
	}
	return "nginx-" + s.Kind + ".conf", nil
}

// inSite runs a command as the customer in a container of its own that sees
// only the website's files. Links in there cannot lead anywhere else.
func inSite(ctx context.Context, s spec.Site, stdin string, extra []string, cmd ...string) (string, error) {
	uid, gid, err := lookup(s.Username)
	if err != nil {
		return "", err
	}
	img := imgNginx
	if onApache() {
		img = siteImage(s)
	}
	if err := needImage(ctx, img); err != nil {
		return "", err
	}
	args := []string{"run", "-i", "--rm", "--network=none", "--read-only", "--cap-drop=all", "--security-opt=no-new-privileges", "--log-driver=none",
		"--tmpfs=/tmp:mode=1777", "--user", fmt.Sprintf("%d:%d", uid, gid), "-v", siteDir(s) + ":/site"}
	if os.Getenv("PANEL_TEST_NO_LIMITS") == "1" {
		args = append(args, "--pids-limit=0")
	}
	args = append(append(args, extra...), "--entrypoint="+cmd[0], img)
	return run(ctx, stdin, "podman", append(args, cmd[1:]...)...)
}

// confOpen puts the settings now in use into the customer's folder, if there
// is no file there yet.
func confOpen(ctx context.Context, s spec.Site) (any, error) {
	std, err := standardConf(s)
	if err != nil {
		return nil, err
	}
	body, err := os.ReadFile(customConf(s))
	if err != nil {
		if body, err = os.ReadFile(stateDir + "/" + std); err != nil {
			return nil, err
		}
	}
	_, err = inSite(ctx, s, string(body), nil, "sh", "-c", "mkdir -p /site/web-server && if [ -s /site/"+confFile()+" ]; then cat >/dev/null; else cat > /site/"+confFile()+"; fi")
	return map[string]string{"file": confFile()}, err
}

// confSave tests the customer's file and starts using it. If the website
// stops answering, the settings from before come back.
func confSave(ctx context.Context, s spec.Site) (any, error) {
	if _, err := standardConf(s); err != nil {
		return nil, err
	}
	body, err := inSite(ctx, s, "", nil, "sh", "-c", "head -c 262145 /site/"+confFile())
	if err != nil || strings.TrimSpace(body) == "" {
		return nil, errors.New("the file " + confFile() + " is missing or empty")
	}
	if len(body) > 262144 {
		return nil, errors.New("the file is larger than 256 KB")
	}
	test := customConf(s) + ".test"
	if err := writeFile(test, body, 0o644); err != nil {
		return nil, err
	}
	defer os.Remove(test)
	var out string
	if onApache() {
		out, err = inSite(ctx, s, "", []string{"-v", test + ":/etc/apache2/sites-enabled/000-default.conf:ro", "-v", stateDir + "/empty.conf:/etc/apache2/ports.conf:ro",
			"-e", "APACHE_RUN_DIR=/tmp", "-e", "APACHE_LOCK_DIR=/tmp", "-e", "APACHE_PID_FILE=/tmp/httpd.pid"}, "apache2-foreground", "-t")
	} else {
		out, err = inSite(ctx, s, "", []string{"-v", test + ":/etc/nginx/nginx.conf:ro"}, "nginx", "-t")
	}
	if err != nil {
		return map[string]any{"ok": false, "error": confError(out)}, nil
	}
	old, oldErr := os.ReadFile(customConf(s))
	if oldErr == nil {
		writeFile(customConf(s)+".prev", string(old), 0o644)
	} else {
		os.Remove(customConf(s) + ".prev")
	}
	if err := writeFile(customConf(s), body, 0o644); err != nil {
		return nil, err
	}
	was := httpUp(ctx, s.Port)
	next := s
	next.Custom = true
	_, err = siteApply(ctx, next)
	if err == nil && was && !upSoon(ctx, s.Port) {
		err = errors.New("the website stopped answering with these settings")
	}
	if err != nil {
		confBack(old, oldErr == nil, s)
		siteApply(ctx, s)
		return map[string]any{"ok": false, "error": err.Error() + ". The settings from before are back."}, nil
	}
	return map[string]any{"ok": true}, nil
}

func confBack(old []byte, had bool, s spec.Site) {
	if had {
		writeFile(customConf(s), string(old), 0o644)
	} else {
		os.Remove(customConf(s))
	}
}

// confUndo goes back one step: to the settings before the last change, or to
// the panel's own.
func confUndo(ctx context.Context, s spec.Site) (any, error) {
	prev, err := os.ReadFile(customConf(s) + ".prev")
	s.Custom = err == nil
	confBack(prev, err == nil, s)
	os.Remove(customConf(s) + ".prev")
	if _, err := siteApply(ctx, s); err != nil {
		return nil, err
	}
	std, err := standardConf(s)
	if err != nil {
		return nil, err
	}
	if !s.Custom {
		if prev, err = os.ReadFile(stateDir + "/" + std); err != nil {
			return nil, err
		}
	}
	// the file they edit shows what runs now; their last version stays beside it
	f := "/site/" + confFile()
	_, err = inSite(ctx, s, string(prev), nil, "sh", "-c", "mkdir -p /site/web-server; [ ! -f "+f+" ] || cp "+f+" "+f+".undone; cat > "+f)
	return map[string]bool{"custom": s.Custom}, err
}

func upSoon(ctx context.Context, port int) bool {
	for i := 0; i < 20; i++ {
		if httpUp(ctx, port) {
			return true
		}
		time.Sleep(500 * time.Millisecond)
	}
	return false
}

// confError turns the web server's own words into something to act on.
func confError(out string) string {
	for _, l := range strings.Split(out, "\n") {
		l = strings.TrimSpace(l)
		if _, m, ok := strings.Cut(l, "[emerg] "); ok {
			if i := strings.Index(m, ": "); i > 0 && strings.Trim(m[:i], "0123456789#") == "" {
				m = m[i+2:]
			}
			return strings.ReplaceAll(strings.ReplaceAll(m, "/etc/nginx/nginx.conf:", "line "), "in /etc/nginx/nginx.conf", "in the file")
		}
		if strings.Contains(l, "Syntax error") {
			return strings.ReplaceAll(strings.TrimPrefix(l, "AH00526: "), "/etc/apache2/sites-enabled/000-default.conf", "the file") + " " + after(out, l)
		}
	}
	if len(out) > 400 {
		out = out[len(out)-400:]
	}
	return strings.TrimSpace(out)
}

func after(out, line string) string {
	_, rest, _ := strings.Cut(out, line)
	first, _, _ := strings.Cut(strings.TrimSpace(rest), "\n")
	return first
}
