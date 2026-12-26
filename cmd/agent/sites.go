// Copyright (C) 2026 Marwan Shokry
// SPDX-License-Identifier: AGPL-3.0-only. Additional terms: see NOTICE

package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"hostpanel/internal/spec"
)

const phpINI = `upload_max_filesize = 128M
post_max_size = 128M
memory_limit = 256M
mysqli.default_socket = /run/mysqld/mysqld.sock
pdo_mysql.default_socket = /run/mysqld/mysqld.sock
`

func siteDir(s spec.Site) string {
	return filepath.Join(dataRoot, s.Username, strconv.FormatInt(s.ID, 10))
}

// container writes the systemd unit for one container. Every value placed in
// it has passed spec.Validate.
func container(s spec.Site, uid, gid int, name, image, exec, extra, tail string, port int) string {
	net := siteNet(s, port)
	return unitFile(s, uid, gid, name, image, exec, "", net, extra, tail)
}

// siteNet connects a container to the customer's network and files. When the
// package's storage is full, the website can read its files but not add any.
func siteNet(s spec.Site, port int) string {
	ro := ""
	if s.ReadOnly && port == s.Port {
		ro = ":ro"
	}
	return fmt.Sprintf("Network=panel-%s.network\nPublishPort=127.0.0.1:%d:8080\nVolume=%s:/site%s", s.Username, port, siteDir(s), ro)
}

func unitFile(s spec.Site, uid, gid int, name, image, exec, unit, net, extra, tail string) string {
	return fmt.Sprintf(`[Unit]
Description=%[1]s for %[2]s
StartLimitIntervalSec=0
%[10]s
[Container]
ContainerName=%[1]s
Image=%[3]s
Exec=%[4]s
User=%[5]d
Group=%[6]d
WorkingDir=/site
Environment=HOME=/site/.home PORT=8080 NODE_ENV=production
%[7]s
Volume=/run/mysqld:/run/mysqld:ro
Volume=`+pgSocket+`:/run/postgresql:ro
Volume=`+sftpServer+`:/panel-sftp:ro
Environment=PGHOST=/run/postgresql PGPORT=5433
%[12]sTmpfs=/tmp:mode=1777
ReadOnly=true
DropCapability=all
NoNewPrivileges=true
Pull=missing
%[9]s
[Service]
Slice=panel-%[8]s.slice
TimeoutStartSec=300
%[11]s`, name, s.Domain, image, exec, uid, gid, net, s.Username, extra+devExtra(), unit, tail, redisEnv(s))
}

// devExtra lets the test containers run where the kernel has no pids controller.
func devExtra() string {
	if os.Getenv("PANEL_TEST_NO_LIMITS") == "1" {
		return "PidsLimit=0\n"
	}
	return "PidsLimit=256\n"
}

func siteApply(ctx context.Context, s spec.Site) (any, error) {
	uid, gid, err := lookup(s.Username)
	if err != nil {
		return nil, err
	}
	dir := siteDir(s)
	if _, err := os.Stat(dir); errors.Is(err, os.ErrNotExist) {
		if err := scaffold(s, dir, uid, gid); err != nil {
			os.RemoveAll(dir)
			return nil, err
		}
	}
	units, images := siteUnits(s, uid, gid)
	for _, img := range images {
		if err := needImage(ctx, img); err != nil {
			return nil, err
		}
	}
	for _, u := range []string{s.Unit() + "-web", s.Unit()} {
		file := quadlets + "/" + u + ".container"
		if body, ok := units[u]; ok && !s.Suspended {
			if err := writeFile(file, body, 0o644); err != nil {
				return nil, err
			}
		} else if _, err := os.Stat(file); err == nil {
			// without its unit file the site stays off after a reboot too
			run(ctx, "", "systemctl", "stop", u+".service")
			os.Remove(file)
		}
	}
	if s.Suspended {
		run(ctx, "", "systemctl", "stop", s.Unit()+"-editor.service")
	}
	side, err := applySide(ctx, s, uid, gid)
	if err != nil {
		return nil, err
	}
	if _, err := run(ctx, "", "systemctl", "daemon-reload"); err != nil {
		return nil, err
	}
	if !s.Suspended {
		if _, err := run(ctx, "", "systemctl", "restart", s.Unit()+".service"); err != nil {
			return nil, err
		}
	}
	if !s.Suspended {
		startSide(ctx, side)
		// a site that does not answer is still made, so its owner can fix it
		wait, cancel := context.WithTimeout(ctx, 20*time.Second)
		waitHTTP(wait, s.Port)
		cancel()
	}
	return nil, writeVhost(ctx, s)
}

// siteUnits returns the containers of a website by name, and their images.
func siteUnits(s spec.Site, uid, gid int) (map[string]string, []string) {
	name := s.Unit()
	tail := "Restart=always\nRestartSec=3\n\n[Install]\nWantedBy=multi-user.target\n"
	mount := func(file, at string) string { return "Volume=" + stateDir + "/" + file + ":" + at + ":ro\n" }
	one := func(img, exec, extra string) (map[string]string, []string) {
		return map[string]string{name: container(s, uid, gid, name, img, exec, extra, tail, s.Port)}, []string{img}
	}
	conf, _ := standardConf(s)
	if _, err := os.Stat(customConf(s)); err == nil && s.Custom {
		conf = fmt.Sprintf("custom/%d.conf", s.ID)
	} else {
		s.Custom = false
	}
	// webFor puts an Nginx in front of the main container, in its network
	webFor := func() string {
		return unitFile(s, uid, gid, name+"-web", imgNginx, "", "BindsTo="+name+".service\nAfter="+name+".service\n",
			"Network="+name+".container\nVolume="+siteDir(s)+":/site:ro",
			mount(conf, "/etc/nginx/nginx.conf")+"Entrypoint=nginx\n", "Restart=always\nRestartSec=1\n")
	}
	app := func(img, exec, extra string) (map[string]string, []string) {
		if !s.Custom {
			return one(img, exec, extra)
		}
		main := unitFile(s, uid, gid, name, img, exec, "Upholds="+name+"-web.service\n", siteNet(s, s.Port), extra+"Environment=PORT=3000 N8N_PORT=3000\n", tail)
		return map[string]string{name: main, name + "-web": webFor()}, []string{img, imgNginx}
	}
	switch {
	case s.Kind == "node":
		return app(siteImage(s), "npm start", "")
	case s.Kind == "python":
		return app(siteImage(s), "sh /site/start.sh", "Environment=PYTHONUNBUFFERED=1\n")
	case s.Kind == "n8n":
		return app(imgN8N, "", "Environment=N8N_PORT=8080 N8N_LISTEN_ADDRESS=0.0.0.0 N8N_USER_FOLDER=/site HOME=/site/.home N8N_DIAGNOSTICS_ENABLED=false N8N_VERSION_NOTIFICATIONS_ENABLED=false N8N_PROXY_HOPS=1 N8N_SECURE_COOKIE=false N8N_HOST="+s.Domain+" WEBHOOK_URL=https://"+s.Domain+"/ N8N_EDITOR_BASE_URL=https://"+s.Domain+"/\n")
	case onApache():
		return one(siteImage(s), "", mount("php.ini", "/usr/local/etc/php/conf.d/panel.ini")+
			mount(conf, "/etc/apache2/sites-enabled/000-default.conf")+mount("empty.conf", "/etc/apache2/ports.conf")+
			"Environment=APACHE_RUN_DIR=/tmp APACHE_LOCK_DIR=/tmp APACHE_PID_FILE=/tmp/httpd.pid\nEntrypoint=apache2-foreground\n")
	case s.Kind == "static":
		return one(imgNginx, "", mount(conf, "/etc/nginx/nginx.conf")+"Entrypoint=nginx\n")
	}
	// Nginx and PHP are two containers that share one network, so PHP is
	// reachable by this website's Nginx only. They start and stop together.
	phpUnit := unitFile(s, uid, gid, name, siteImage(s), "-y /panel-fpm.conf", "Upholds="+name+"-web.service\n",
		siteNet(s, s.Port),
		mount("php.ini", "/usr/local/etc/php/conf.d/panel.ini")+mount("fpm.conf", "/panel-fpm.conf")+"Entrypoint=php-fpm\n", tail)
	return map[string]string{name: phpUnit, name + "-web": webFor()}, []string{siteImage(s), imgNginx}
}

// scaffold fills a folder the customer has never had access to.
func scaffold(s spec.Site, dir string, uid, gid int) error {
	files := map[string]string{}
	switch s.Kind {
	case "node":
		files["package.json"] = `{
  "name": "my-app",
  "private": true,
  "scripts": { "start": "node server.js" }
}
`
		files["server.js"] = `const http = require("node:http");

http
  .createServer((req, res) => {
    res.setHeader("Content-Type", "text/html; charset=utf-8");
    res.end("<h1>Your Node.js app is running</h1><p>Edit server.js in VS Code, then press Restart.</p>");
  })
  .listen(process.env.PORT);
`
	case "python":
		files["requirements.txt"] = "# one package per line, for example:\n# flask\n"
		files["app.py"] = `import os
from http.server import BaseHTTPRequestHandler, HTTPServer


class App(BaseHTTPRequestHandler):
    def do_GET(self):
        self.send_response(200)
        self.send_header("Content-Type", "text/html; charset=utf-8")
        self.end_headers()
        self.wfile.write(b"<h1>Your Python app is running</h1><p>Edit app.py in VS Code, then press Restart.</p>")


HTTPServer(("0.0.0.0", int(os.environ["PORT"])), App).serve_forever()
`
		files["start.sh"] = `# Runs each time the website starts. For Flask, Django or FastAPI, put your
# packages in requirements.txt and replace the last line, for example:
#   exec .venv/bin/gunicorn -b 0.0.0.0:$PORT app:app
cd /site
# a new Python version needs new packages
[ -d ".venv/lib/python$(python -c 'import sys; print("%d.%d" % sys.version_info[:2])')" ] || python -m venv --clear .venv
if grep -qv '^ *#' requirements.txt; then .venv/bin/pip install -q -r requirements.txt; fi
exec .venv/bin/python app.py
`
	case "static":
		files["public/index.html"] = "<!doctype html>\n<meta charset=\"utf-8\">\n<title>Your website is ready</title>\n<h1>Your website is ready</h1>\n<p>Edit public/index.html in VS Code.</p>\n"
	case "php":
		files["public/index.php"] = "<h1>Your website is ready</h1>\n<p>PHP <?= PHP_VERSION ?>. Edit public/index.php in VS Code.</p>\n"
	}
	if s.Kind == "n8n" {
		files["README.txt"] = "n8n keeps its workflows in the .n8n folder.\n"
	}
	for _, d := range []string{"", "public", ".home"} {
		p := filepath.Join(dir, d)
		if err := os.MkdirAll(p, 0o750); err != nil {
			return err
		}
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o640); err != nil {
			return err
		}
	}
	return filepath.WalkDir(dir, func(p string, _ os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		return os.Lchown(p, uid, gid)
	})
}

func certDir(s spec.Site) string { return "/etc/letsencrypt/live/panel-" + strconv.FormatInt(s.ID, 10) }

func siteDelete(ctx context.Context, s spec.Site) (any, error) {
	if _, _, err := lookup(s.Username); err != nil {
		return nil, err
	}
	off := s
	off.Suspended, off.Redis, off.Workers = true, false, nil
	if _, err := applySide(ctx, off, 0, 0); err != nil {
		return nil, err
	}
	for _, u := range []string{s.Unit() + "-editor", s.Unit() + "-web", s.Unit()} {
		run(ctx, "", "systemctl", "stop", u+".service")
		os.Remove(quadlets + "/" + u + ".container")
		run(ctx, "", "systemctl", "reset-failed", u+".service")
	}
	os.Remove(web.dir + "/" + s.Unit() + ".conf")
	if _, err := os.Stat(certDir(s)); err == nil {
		run(ctx, "", "certbot", "delete", "--non-interactive", "--cert-name", filepath.Base(certDir(s)))
	}
	if onApache() {
		apacheCacheDir(vhost{id: s.ID})
	}
	for _, x := range []string{"", ".prev", ".test"} {
		os.Remove(customConf(s) + x)
	}
	os.Remove(gitKey(s))
	run(ctx, "", "systemctl", "daemon-reload")
	run(ctx, "", "systemctl", "reload-or-restart", web.service)
	return nil, os.RemoveAll(siteDir(s))
}

func siteRestart(ctx context.Context, s spec.Site) (any, error) {
	if _, _, err := lookup(s.Username); err != nil {
		return nil, err
	}
	if s.Suspended {
		return nil, errors.New("this account is deactivated")
	}
	_, err := run(ctx, "", "systemctl", "restart", s.Unit()+".service")
	if err == nil { // workers keep old code in memory
		names := []string{}
		for _, w := range s.Workers {
			names = append(names, fmt.Sprintf("%s-w%d", s.Unit(), w.ID))
		}
		startSide(ctx, names)
	}
	return nil, err
}

func siteLogs(ctx context.Context, s spec.Site) (any, error) {
	if _, _, err := lookup(s.Username); err != nil {
		return nil, err
	}
	out, err := run(ctx, "", "journalctl", "-u", s.Unit()+".service", "-u", s.Unit()+"-web.service", "-n", "200", "--no-pager", "-o", "short-iso")
	return map[string]string{"logs": out}, err
}

// siteRestarts says how often a website crashed since its last start.
func siteRestarts(ctx context.Context, s spec.Site) (any, error) {
	out, err := run(ctx, "", "systemctl", "show", s.Unit()+".service", "--value", "-p", "NRestarts")
	n, _ := strconv.Atoi(strings.TrimSpace(out))
	return map[string]int{"restarts": n}, err
}

func siteUsage(ctx context.Context, s spec.Site) (any, error) {
	if _, _, err := lookup(s.Username); err != nil {
		return nil, err
	}
	out, err := run(ctx, "", "du", "-sb", "--", siteDir(s))
	if err != nil {
		return nil, err
	}
	n, _ := strconv.ParseInt(strings.Fields(out)[0], 10, 64)
	st, _ := run(ctx, "", "systemctl", "is-active", s.Unit()+".service")
	use := map[string]uint64{}
	for _, u := range []string{s.Unit(), s.Unit() + "-web"} {
		out, _ := run(ctx, "", "systemctl", "show", u+".service", "-p", "MemoryCurrent", "-p", "CPUUsageNSec")
		for _, l := range strings.Split(out, "\n") {
			k, v, _ := strings.Cut(l, "=")
			if x, err := strconv.ParseUint(v, 10, 64); err == nil && x < 1<<62 {
				use[k] += x
			}
		}
	}
	return map[string]any{"bytes": n, "state": strings.TrimSpace(st), "mem": use["MemoryCurrent"], "cpu_ms": use["CPUUsageNSec"] / 1e6, "cert_days": certDays(ctx, s)}, nil
}

type certReq struct {
	Site  spec.Site `json:"site"`
	Email string    `json:"email"`
}

func (c certReq) Validate() error {
	if !spec.Email(c.Email) {
		return errors.New("a contact email is needed for certificates")
	}
	return c.Site.Validate()
}

func siteCert(ctx context.Context, c certReq) (any, error) {
	if _, _, err := lookup(c.Site.Username); err != nil {
		return nil, err
	}
	args := []string{"certonly", "--non-interactive", "--agree-tos", "--email", c.Email, "--webroot", "-w", webRoot,
		"--cert-name", filepath.Base(certDir(c.Site)), "--deploy-hook", "systemctl reload " + web.service, "-d", c.Site.Domain}
	if ips, err := net.DefaultResolver.LookupHost(ctx, "www."+c.Site.Domain); err == nil && len(ips) > 0 {
		args = append(args, "-d", "www."+c.Site.Domain)
	}
	if _, err := run(ctx, "", "certbot", args...); err != nil {
		return nil, err
	}
	if c.Site.Kind == "wordpress" { // its own links would still say http
		if uid, gid, err := lookup(c.Site.Username); err == nil {
			d := c.Site.Domain
			if _, err := wp(ctx, c.Site, siteDir(c.Site), uid, gid, "search-replace", "http://"+d, "https://"+d, "--all-tables-with-prefix", "--skip-columns=guid", "--report-changed-only"); err != nil {
				log.Printf("%s: %v", d, err)
			}
		}
	}
	return nil, writeVhost(ctx, c.Site)
}

func editorStart(ctx context.Context, s spec.Site) (any, error) {
	uid, gid, err := lookup(s.Username)
	if err != nil {
		return nil, err
	}
	if s.Suspended {
		return nil, errors.New("this account is deactivated")
	}
	name := s.Unit() + "-editor"
	// The first start writes the settings file, as the customer and inside the
	// container, so a link planted in the customer's files cannot fool root.
	// Customers can turn the AI chat panel back on in VS Code's settings.
	// PHP runs in the website's container and not in this one, so VS Code's own PHP
	// check can only show a notice. It is switched off in older settings files too,
	// unless the customer has set it.
	const settings = "/site/.home/vscode/User"
	exec := `-c "[ -e ` + settings + `/settings.json ] || { mkdir -p ` + settings + ` && echo '{\"chat.disableAIFeatures\": true, \"workbench.secondarySideBar.defaultVisibility\": \"hidden\"}' > ` + settings + `/settings.json; }; ` +
		`grep -q php.validate.enable ` + settings + `/settings.json || sed -i '0,/{/s//{\"php.validate.enable\": false, /' ` + settings + `/settings.json; exec /usr/bin/code-server ` +
		"--bind-addr 0.0.0.0:8080 --auth none --disable-proxy --disable-telemetry --disable-update-check --disable-workspace-trust " +
		"--idle-timeout-seconds 1800 --user-data-dir /site/.home/vscode /site\""
	mu.Lock()
	err = writeFile(quadlets+"/"+name+".container", container(s, uid, gid, name, imgEditor, exec, "Entrypoint=/bin/sh\n", "Restart=no\n", s.EditorPort), 0o644)
	if err == nil {
		_, err = run(ctx, "", "systemctl", "daemon-reload")
	}
	mu.Unlock()
	if err != nil {
		return nil, err
	}
	if _, err := run(ctx, "", "systemctl", "start", name+".service"); err != nil {
		return nil, err
	}
	return nil, waitHTTP(ctx, s.EditorPort)
}

func editorStop(ctx context.Context, s spec.Site) (any, error) {
	_, err := run(ctx, "", "systemctl", "stop", s.Unit()+"-editor.service")
	return nil, err
}

func waitHTTP(ctx context.Context, port int) error {
	for deadline := time.Now().Add(2 * time.Minute); time.Now().Before(deadline); time.Sleep(300 * time.Millisecond) {
		if httpUp(ctx, port) {
			return nil
		}
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	return errors.New("the service started but does not answer yet")
}
