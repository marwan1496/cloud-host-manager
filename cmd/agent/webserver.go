// Copyright (C) 2026 Marwan Shokry
// SPDX-License-Identifier: AGPL-3.0-only. Additional terms: see NOTICE

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"hostpanel/internal/spec"
)

// The server runs either Nginx or Apache, chosen when the panel is installed.
// It holds the certificates and passes each request to the site's container.
// PHP sites get the same kind of web server inside their container, so
// .htaccess files work on an Apache server.
type webServer struct {
	service string // systemd service
	dir     string // one file per website
	test    []string
	vhost   func(v vhost) string
}

type vhost struct {
	names, domain, cert string // cert is the certificate folder, or empty
	port                int
	off                 bool
	rev                 string // proves that the new settings are live
	id                  int64
	cache               int
	staging             bool
}

var web webServer

func pickWebServer() error {
	switch os.Getenv("PANEL_WEBSERVER") {
	case "", "nginx":
		web = webServer{"nginx", "/etc/nginx/panel", []string{"nginx", "-t"}, nginxVhost}
	case "apache":
		web = webServer{"apache2", "/etc/apache2/panel", []string{"apache2ctl", "-t"}, apacheVhost}
	default:
		return errors.New("PANEL_WEBSERVER must be nginx or apache")
	}
	return nil
}

func onApache() bool { return web.service == "apache2" }

const offPage = "<h1>This website is not active</h1><p>Please contact your hosting provider.</p>"

func nginxVhost(v vhost) string {
	backend := fmt.Sprintf(`location / {
    proxy_pass http://127.0.0.1:%d;
    proxy_http_version 1.1;
    proxy_set_header Host $http_host;
    proxy_set_header X-Real-IP $remote_addr;
    proxy_set_header X-Forwarded-For $remote_addr;
    proxy_set_header X-Forwarded-Proto $scheme;
    proxy_set_header Upgrade $http_upgrade;
    proxy_set_header Connection $panel_upgrade;
    proxy_read_timeout 300s;%s
  }`, v.port, nginxCache(v)+nginxStaging(v))
	if v.off {
		backend = `location / { default_type text/html; return 503 "` + offPage + `"; }`
	}
	ipv6, ipv6tls := "listen [::]:80;", "listen [::]:443 ssl;"
	if noIPv6() {
		ipv6, ipv6tls = "", ""
	}
	log := fmt.Sprintf("access_log %s panel_visits;\n  set $panel_site %d;", accessLog, v.id)
	acme := log + "\n  location /.well-known/acme-challenge/ { root " + webRoot + "; }\n  location = /.well-known/panel-rev { access_log off; return 200 " + v.rev + "; }"
	if v.cert == "" {
		return fmt.Sprintf("server {\n  listen 80;\n  %s\n  server_name %s;\n  client_max_body_size 128m;\n  %s\n  %s\n}\n", ipv6, v.names, acme, backend)
	}
	return fmt.Sprintf(`server {
  listen 80;
  %[5]s
  server_name %[1]s;
  %[2]s
  location / { return 301 https://$host$request_uri; }
}
server {
  listen 443 ssl;
  %[6]s
  http2 on;
  server_name %[1]s;
  client_max_body_size 128m;
  ssl_certificate %[3]s/fullchain.pem;
  ssl_certificate_key %[3]s/privkey.pem;
  %[4]s
}
`, v.names, acme, v.cert, backend, ipv6, ipv6tls)
}

func apacheVhost(v vhost) string {
	backend := func(scheme string) string {
		if v.off {
			return "ErrorDocument 503 \"" + offPage + "\"\n  RewriteEngine On\n  RewriteRule ^ - [R=503,L]"
		}
		return fmt.Sprintf(`LimitRequestBody 134217728
  AllowEncodedSlashes NoDecode
  ProxyPreserveHost On
  ProxyTimeout 300
  RequestHeader set X-Real-IP "%%{REMOTE_ADDR}s"
  RequestHeader unset X-Forwarded-For
  RequestHeader set X-Forwarded-Proto %s%s
  ProxyPass / http://127.0.0.1:%d/ upgrade=websocket nocanon retry=0`, scheme, apacheCache(v)+apacheStaging(v), v.port)
	}
	name, alias, _ := strings.Cut(v.names, " ")
	head := func(port int) string {
		return fmt.Sprintf("<VirtualHost *:%d>\n  ServerName %s\n  ServerAlias %s\n  CustomLog %s \"%d\\t%%{sec}t\\t%%D\\t%%B\\t%%>s\\t%%{cache-status}e\\t%%a\\t%%m\\t%%U\\t%%{Referer}i\\t%%{User-Agent}i\" \"expr=!(%%{REQUEST_URI} =~ m#^/.well-known/#)\"\n", port, name, alias, accessLog, v.id)
	}
	acme := fmt.Sprintf(`Alias /.well-known/acme-challenge/ %[1]s/.well-known/acme-challenge/
  Alias /.well-known/panel-rev %[1]s/rev/%[2]s
  <Directory %[1]s>
    Require all granted
  </Directory>
  ProxyPass /.well-known/acme-challenge/ !
  ProxyPass /.well-known/panel-rev !
`, webRoot, v.rev)
	if v.off {
		acme += "  RewriteEngine On\n  RewriteRule ^/\\.well-known/(acme-challenge/|panel-rev$) - [L]\n"
	}
	if v.cert == "" {
		return head(80) + "  " + acme + "  " + backend("http") + "\n</VirtualHost>\n"
	}
	return head(80) + "  " + acme + `  RewriteEngine On
  RewriteRule ^/\.well-known/(acme-challenge/|panel-rev$) - [L]
  RewriteRule ^ https://%{HTTP_HOST}%{REQUEST_URI} [R=301,NE,L]
</VirtualHost>
` + head(443) + `  Protocols h2 http/1.1
  SSLEngine on
  SSLCertificateFile ` + v.cert + `/fullchain.pem
  SSLCertificateKeyFile ` + v.cert + "/privkey.pem\n  " + backend("https") + "\n</VirtualHost>\n"
}

// Pages for visitors who are signed in, have a basket or left a comment are
// never kept or served from the page cache.
const noCacheCookies = "wordpress_logged_in|wp-postpass|comment_author|woocommerce_items_in_cart|woocommerce_cart_hash|laravel_session|PHPSESSID|session"

func nginxCache(v vhost) string {
	if v.cache == 0 {
		return ""
	}
	return fmt.Sprintf(`
    proxy_cache panel;
    proxy_cache_key "%d.%d$scheme$host$request_uri";
    proxy_cache_valid 200 301 10m;
    proxy_cache_bypass $panel_private;
    proxy_no_cache $panel_private;
    proxy_cache_lock on;
    proxy_cache_use_stale error timeout updating http_502 http_503;
    add_header X-Page-Cache $upstream_cache_status always;`, v.id, v.cache)
}

func nginxStaging(v vhost) string {
	if v.staging {
		return "\n    add_header X-Robots-Tag \"noindex, nofollow\" always;"
	}
	return ""
}

func apacheStaging(v vhost) string {
	if v.staging {
		return "\n  Header always set X-Robots-Tag \"noindex, nofollow\""
	}
	return ""
}

func apacheCache(v vhost) string {
	if v.cache == 0 {
		return ""
	}
	// The number makes a new folder, which empties the cache at once. A visitor
	// who is signed in gets a mark that no cached page has, so none matches.
	return fmt.Sprintf(`
  SetEnvIfExpr "%%{HTTP_COOKIE} =~ /(%[1]s)/ || %%{HTTP:Authorization} != ''" no-cache
  RequestHeader unset X-Panel-Private
  RequestHeader set X-Panel-Private "expr=%%{TIME}%%{REMOTE_ADDR}%%{REMOTE_PORT}" env=no-cache
  Header merge Vary X-Panel-Private
  CacheQuickHandler off
  CacheRoot /var/cache/apache2/panel/%[2]d-%[3]d
  CacheEnable disk /
  CacheDefaultExpire 600
  CacheMaxExpire 600
  CacheIgnoreNoLastMod On
  CacheIgnoreHeaders Set-Cookie
  CacheHeader on`, noCacheCookies, v.id, v.cache)
}

const apacheCaches = "/var/cache/apache2/panel"

// apacheCacheDir makes the folder of a website's page cache and removes the
// folders it used before.
func apacheCacheDir(v vhost) error {
	now := fmt.Sprintf("%s/%d-%d", apacheCaches, v.id, v.cache)
	old, _ := filepath.Glob(fmt.Sprintf("%s/%d-*", apacheCaches, v.id))
	for _, d := range old {
		if d != now || v.cache == 0 {
			os.RemoveAll(d)
		}
	}
	if v.cache == 0 {
		return nil
	}
	u, err := user.Lookup("www-data")
	if err != nil {
		return err
	}
	uid, _ := strconv.Atoi(u.Uid)
	gid, _ := strconv.Atoi(u.Gid)
	if err := os.MkdirAll(now, 0o750); err != nil {
		return err
	}
	return os.Chown(now, uid, gid)
}

func noIPv6() bool {
	_, err := os.Stat("/proc/net/if_inet6")
	return err != nil
}

func writeVhost(ctx context.Context, s spec.Site) error {
	v := vhost{names: s.Domain + " www." + s.Domain, domain: s.Domain, port: s.Port, off: s.Suspended, id: s.ID, cache: s.Cache, staging: s.Staging, rev: strconv.FormatInt(time.Now().UnixNano(), 36)}
	if _, err := os.Stat(certDir(s) + "/fullchain.pem"); err == nil {
		v.cert = certDir(s)
	}
	if onApache() {
		if err := apacheCacheDir(v); err != nil {
			return err
		}
		rev := webRoot + "/rev/" + v.rev
		if err := writeFile(rev, v.rev, 0o644); err != nil {
			return err
		}
		defer os.Remove(rev)
	}
	if err := replaceVhost(ctx, web.dir+"/"+s.Unit()+".conf", web.vhost(v)); err != nil {
		return err
	}
	// the web server reloads in the background; wait until the new settings are live
	for i := 0; i < 100; i++ {
		req, _ := http.NewRequestWithContext(ctx, "GET", "http://127.0.0.1/.well-known/panel-rev", nil)
		req.Host = s.Domain
		if res, err := http.DefaultTransport.RoundTrip(req); err == nil {
			b, _ := io.ReadAll(io.LimitReader(res.Body, 64))
			res.Body.Close()
			if string(b) == v.rev {
				return nil
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	return errors.New("the web server did not load the new settings")
}

// replaceVhost keeps the old file if the web server does not accept the new
// one, so a bad site cannot take the others down.
func replaceVhost(ctx context.Context, path, conf string) error {
	old, oldErr := os.ReadFile(path)
	if err := writeFile(path, conf, 0o644); err != nil {
		return err
	}
	if _, err := run(ctx, "", web.test[0], web.test[1:]...); err != nil {
		if oldErr == nil {
			writeFile(path, string(old), 0o644)
		} else {
			os.Remove(path)
		}
		return err
	}
	_, err := run(ctx, "", "systemctl", "reload-or-restart", web.service)
	return err
}

/* ---- the web server inside a site's container ---- */

func apacheSite(kind string) string {
	extra := ""
	if kind == "static" {
		extra = "    php_admin_flag engine off\n    <FilesMatch \"\\.(php|phar|phtml)$\">\n      Require all denied\n    </FilesMatch>\n"
	}
	return `ServerName localhost
ServerTokens Prod
Listen 8080
PidFile /tmp/httpd.pid
<VirtualHost *:8080>
  DocumentRoot /site/public
  SetEnvIf X-Forwarded-Proto "^https$" HTTPS=on
  <Directory /site/public>
    AllowOverride All
    Require all granted
    Options -Indexes +SymLinksIfOwnerMatch
` + extra + `  </Directory>
  <LocationMatch "/\.(?!well-known/)">
    Require all denied
  </LocationMatch>
  ErrorLog /proc/self/fd/2
  CustomLog /proc/self/fd/1 combined
</VirtualHost>
`
}

func nginxSite(kind string) string {
	const php = `
      include /etc/nginx/fastcgi_params;
      fastcgi_param SCRIPT_FILENAME $document_root$fastcgi_script_name;
      fastcgi_param HTTPS $site_https;
      fastcgi_param HTTP_HOST $http_host;
      fastcgi_param SERVER_NAME $host;
      fastcgi_read_timeout 300s;
      fastcgi_buffers 16 16k;
      fastcgi_buffer_size 32k;
      fastcgi_pass 127.0.0.1:9000;
    }`
	const anyPHP = "\n    location ~ \\.php$ {\n      try_files $uri =404;" + php
	rules := map[string]string{
		"static": `location / { try_files $uri $uri/ $uri.html =404; }
    location ~ \.(php|phar|phtml)$ { return 404; }`,
		"php": `location / { try_files $uri $uri/ /index.php?$args; }` + anyPHP,
		"wordpress": `location / { try_files $uri $uri/ /index.php?$args; }
    location ~* ^/wp-content/uploads/.*\.(php|phar|phtml)$ { return 403; }
    location ~* ^/(wp-config\.php|readme\.html|license\.txt)$ { return 403; }
    location ~* \.(css|js|jpe?g|png|gif|webp|avif|svg|ico|woff2?)$ { expires 30d; try_files $uri /index.php?$args; }` + anyPHP,
		// only the front controller runs, as Laravel's own guide advises
		"laravel": `location / { try_files $uri $uri/ /index.php?$query_string; }
    location = /index.php {` + php + `
    location ~ \.php$ { return 404; }`,
	}[kind]
	return `daemon off;
worker_processes 1;
pid /tmp/nginx.pid;
error_log /proc/self/fd/2 warn;
events { worker_connections 1024; }
http {
  include /etc/nginx/mime.types;
  default_type application/octet-stream;
  server_tokens off;
  sendfile on;
  gzip on;
  gzip_types text/css application/javascript application/json image/svg+xml text/plain;
  client_max_body_size 128m;
  client_body_temp_path /tmp/body;
  proxy_temp_path /tmp/proxy;
  fastcgi_temp_path /tmp/fastcgi;
  uwsgi_temp_path /tmp/uwsgi;
  scgi_temp_path /tmp/scgi;
  # only this server's own web server can reach this port
  set_real_ip_from 0.0.0.0/0;
  real_ip_header X-Real-IP;
  access_log /proc/self/fd/1;
  map $http_x_forwarded_proto $site_https { default ''; https on; }
  server {
    listen 8080;
    root /site/public;
    index index.php index.html;
    absolute_redirect off;
    disable_symlinks if_not_owner from=$document_root;
    location ^~ /.well-known/ { try_files $uri =404; }
    location ~ /\. { return 403; }
    ` + rules + `
  }
}
`
}

const fpmConf = `[global]
daemonize = no
pid = /tmp/fpm.pid
error_log = /proc/self/fd/2
[www]
listen = 127.0.0.1:9000
pm = ondemand
pm.max_children = 20
pm.process_idle_timeout = 30s
pm.max_requests = 500
clear_env = no
catch_workers_output = yes
decorate_workers_output = no
`

// siteConfigs writes the settings files that the site containers mount.
// nginxApp is the file a Node.js or Python website starts from when its owner
// wants to change web server settings. The app itself then listens on port 3000.
const nginxApp = `daemon off;
worker_processes 1;
pid /tmp/nginx.pid;
error_log /proc/self/fd/2 warn;
events { worker_connections 1024; }
http {
  include /etc/nginx/mime.types;
  server_tokens off;
  gzip on;
  gzip_types text/css application/javascript application/json image/svg+xml text/plain;
  client_max_body_size 128m;
  client_body_temp_path /tmp/body;
  proxy_temp_path /tmp/proxy;
  fastcgi_temp_path /tmp/fastcgi;
  uwsgi_temp_path /tmp/uwsgi;
  scgi_temp_path /tmp/scgi;
  access_log off;
  map $http_upgrade $upgrade { default upgrade; '' ''; }
  server {
    listen 8080;
    root /site/public;
    location / {
      proxy_pass http://127.0.0.1:3000;
      proxy_http_version 1.1;
      proxy_set_header Host $http_host;
      proxy_set_header X-Real-IP $http_x_real_ip;
      proxy_set_header X-Forwarded-For $http_x_real_ip;
      proxy_set_header X-Forwarded-Proto $http_x_forwarded_proto;
      proxy_set_header Upgrade $http_upgrade;
      proxy_set_header Connection $upgrade;
      proxy_read_timeout 300s;
    }
  }
}
`

func siteConfigs() error {
	files := map[string]string{"php.ini": phpINI, "fpm.conf": fpmConf, "empty.conf": "", "nginx-app.conf": nginxApp, "cache-keep.conf": cacheKeep, "cache-drop.conf": cacheDrop}
	for _, k := range []string{"static", "php", "wordpress", "laravel"} {
		files["nginx-"+k+".conf"] = nginxSite(k)
	}
	files["apache-php.conf"], files["apache-static.conf"] = apacheSite("php"), apacheSite("static")
	for name, body := range files {
		if err := writeFile(stateDir+"/"+name, body, 0o644); err != nil {
			return err
		}
	}
	return nil
}

// needImage waits for the background download that starts at installation.
// The panel fetches PHP, Node.js and Python itself before it names them here.
func needImage(ctx context.Context, img string) error {
	if _, err := run(ctx, "", "podman", "image", "exists", img); err == nil {
		return nil
	}
	if strings.HasPrefix(img, "localhost/") {
		return errors.New("the software for this website is not downloaded yet; try again in a few minutes")
	}
	if img != imgNginx && img != imgEditor && img != imgWebmail {
		return getImage(ctx, img)
	}
	_, err := run(ctx, "", "systemctl", "start", "panel-images.service")
	if _, e := run(ctx, "", "podman", "image", "exists", img); e == nil {
		return nil // another image failed, not this one
	}
	return fmt.Errorf("the website software is not downloaded yet: %v", err)
}
