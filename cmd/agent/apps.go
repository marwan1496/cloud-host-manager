// Copyright (C) 2026 Marwan Shokry
// SPDX-License-Identifier: AGPL-3.0-only. Additional terms: see NOTICE

package main

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"hostpanel/internal/spec"
)

func httpUp(ctx context.Context, port int) bool {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", fmt.Sprintf("http://127.0.0.1:%d/", port), nil)
	res, err := http.DefaultTransport.RoundTrip(req)
	if err != nil {
		return false
	}
	res.Body.Close()
	return true
}

/* ---- WordPress ---- */

// The script is fixed. The settings reach it as JSON on standard input, so
// nothing a customer types becomes code.
// webPort puts the port of the websites in their own address. It is empty on a
// server, and set when the panel runs inside Docker on a laptop.
func webPort(script string) string {
	p := os.Getenv("PANEL_WEB_PORT")
	if p != "" {
		p = ":" + p
	}
	return strings.ReplaceAll(script, "@PORT@", p)
}

const wpScript = `<?php
$c = json_decode(stream_get_contents(STDIN), true);
$cfg = "<?php\n";
foreach (['DB_NAME' => $c['db_name'], 'DB_USER' => $c['db_name'], 'DB_PASSWORD' => $c['db_password'], 'DB_HOST' => 'localhost', 'DB_CHARSET' => 'utf8mb4', 'DB_COLLATE' => ''] as $k => $v)
  $cfg .= "define('$k', " . var_export($v, true) . ");\n";
foreach (['AUTH_KEY','SECURE_AUTH_KEY','LOGGED_IN_KEY','NONCE_KEY','AUTH_SALT','SECURE_AUTH_SALT','LOGGED_IN_SALT','NONCE_SALT'] as $k)
  $cfg .= "define('$k', '" . bin2hex(random_bytes(32)) . "');\n";
$cfg .= "\$table_prefix = 'wp_';\nif ((\$_SERVER['HTTP_X_FORWARDED_PROTO'] ?? '') === 'https') { \$_SERVER['HTTPS'] = 'on'; }\n";
$cfg .= "if (!defined('ABSPATH')) { define('ABSPATH', __DIR__ . '/'); }\nrequire_once ABSPATH . 'wp-settings.php';\n";
if (file_put_contents('/site/public/wp-config.php', $cfg) === false) { fwrite(STDERR, "cannot write wp-config.php"); exit(1); }
chmod('/site/public/wp-config.php', 0640);
$_SERVER['HTTP_HOST'] = $c['site']['domain'];
$_SERVER['REQUEST_URI'] = '/';
define('WP_INSTALLING', true);
require '/site/public/wp-load.php';
require ABSPATH . 'wp-admin/includes/upgrade.php';
add_filter('pre_wp_mail', '__return_true');
$r = wp_install($c['title'], $c['admin_user'], $c['admin_email'], true, '', $c['admin_pass']);
if (is_wp_error($r)) { fwrite(STDERR, $r->get_error_message()); exit(1); }
update_option('siteurl', 'http://' . $c['site']['domain'] . '@PORT@');
update_option('home', 'http://' . $c['site']['domain'] . '@PORT@');
echo "installed";
`

func wordpressInstall(ctx context.Context, w spec.WordPress) (any, error) {
	uid, gid, err := lookup(w.Site.Username)
	if err != nil {
		return nil, err
	}
	if err := writeFile(stateDir+"/wp-install.php", webPort(wpScript), 0o644); err != nil {
		return nil, err
	}
	base := []string{"exec", "-i", "--user", fmt.Sprintf("%d:%d", uid, gid), w.Site.Unit()}
	if _, err := run(ctx, "", "podman", append(base, "cp", "-r", "/usr/src/wordpress/.", "/site/public/")...); err != nil {
		return nil, err
	}
	in, _ := json.Marshal(w)
	out, err := runPHP(ctx, w.Site, uid, gid, string(in), "wp-install.php")
	if err == nil && !strings.Contains(out, "installed") {
		err = fmt.Errorf("WordPress did not finish installing: %s", out)
	}
	return nil, err
}

// runPHP runs one of the panel's own scripts as the customer, in a container
// with the website's files and no network.
func runPHP(ctx context.Context, s spec.Site, uid, gid int, in, script string) (string, error) {
	args := []string{"run", "-i", "--rm", "--network=none", "--read-only", "--cap-drop=all", "--security-opt=no-new-privileges",
		"--user", fmt.Sprintf("%d:%d", uid, gid), "-e", "HOME=/tmp", "-v", siteDir(s) + ":/site", "-v", "/run/mysqld:/run/mysqld:ro",
		"-v", stateDir + "/php.ini:/usr/local/etc/php/conf.d/panel.ini:ro", "-v", stateDir + "/" + script + ":/install.php:ro", "--entrypoint=php"}
	if os.Getenv("PANEL_TEST_NO_LIMITS") == "1" {
		args = append(args, "--pids-limit=0")
	}
	return run(ctx, in, "podman", append(args, siteImage(s), "/install.php")...)
}

/* ---- Laravel ---- */

const laravelScript = `<?php
$c = json_decode(stream_get_contents(STDIN), true);
$env = file_get_contents('/site/.env.example');
$set = ['APP_NAME' => 'Laravel', 'APP_ENV' => 'production', 'APP_DEBUG' => 'false', 'APP_URL' => 'http://' . $c['site']['domain'] . '@PORT@',
  'APP_KEY' => 'base64:' . base64_encode(random_bytes(32)), 'DB_CONNECTION' => 'mysql', 'DB_HOST' => 'localhost', 'DB_SOCKET' => '/run/mysqld/mysqld.sock',
  'DB_DATABASE' => $c['db_name'], 'DB_USERNAME' => $c['db_name'], 'DB_PASSWORD' => $c['db_password']];
foreach ($set as $k => $v) {
  $env = preg_replace('/^#? ?' . $k . '=.*$/m', $k . '=' . $v, $env, 1, $n);
  if (!$n) $env .= "\n$k=$v\n";
}
if (file_put_contents('/site/.env', $env) === false) { fwrite(STDERR, 'cannot write .env'); exit(1); }
chmod('/site/.env', 0640);
chdir('/site');
foreach (['package:discover', 'migrate --force'] as $cmd) {
  passthru('php artisan ' . $cmd . ' 2>&1', $code);
  if ($code) exit(1);
}
echo 'installed';
`

func laravelInstall(ctx context.Context, l spec.Laravel) (any, error) {
	uid, gid, err := lookup(l.Site.Username)
	if err != nil {
		return nil, err
	}
	if err := writeFile(stateDir+"/laravel-install.php", webPort(laravelScript), 0o644); err != nil {
		return nil, err
	}
	if _, err := run(ctx, "", "podman", "exec", "--user", fmt.Sprintf("%d:%d", uid, gid), l.Site.Unit(), "cp", "-r", "/usr/src/laravel/.", "/site/"); err != nil {
		return nil, err
	}
	in, _ := json.Marshal(l)
	out, err := runPHP(ctx, l.Site, uid, gid, string(in), "laravel-install.php")
	if err == nil && !strings.HasSuffix(out, "installed") {
		err = fmt.Errorf("Laravel did not finish installing: %s", out)
	}
	return nil, err
}

/* ---- email ---- */

func mailApply(ctx context.Context, m spec.Mail) (any, error) {
	var domains, boxes, senders, users strings.Builder
	for _, d := range m.Domains {
		fmt.Fprintf(&domains, "%s ok\n", d)
	}
	for _, b := range m.Mailboxes {
		fmt.Fprintf(&boxes, "%s ok\n", b.Address)
		// whether and how much it may send is decided by paneld, see maySend
		fmt.Fprintf(&senders, "%s %s\n", b.Address, b.Address)
		// a deactivated account still receives mail but cannot sign in or send
		pw := map[string]string{"$2": "{BLF-CRYPT}", "$5": "{SHA256-CRYPT}", "$6": "{SHA512-CRYPT}"}[b.Hash[:2]] + b.Hash
		if !b.Active {
			pw = "{SHA256.HEX}" + strings.Repeat("0", 64) // no password has this hash
		}
		fmt.Fprintf(&users, "%s:%s::::::userdb_quota_storage_size=%dM\n", b.Address, pw, b.QuotaMB)
	}
	dg, err := user.LookupGroup("dovecot")
	if err != nil {
		return nil, err
	}
	gid, _ := strconv.Atoi(dg.Gid)
	for path, body := range map[string]string{"/etc/postfix/panel-domains": domains.String(), "/etc/postfix/panel-mailboxes": boxes.String(), "/etc/postfix/panel-senders": senders.String()} {
		if err := writeFile(path, body, 0o644); err != nil {
			return nil, err
		}
	}
	if err := writeFile("/etc/dovecot/panel-users", users.String(), 0o640); err != nil {
		return nil, err
	}
	if err := os.Chown("/etc/dovecot/panel-users", 0, gid); err != nil {
		return nil, err
	}
	if _, err := run(ctx, "", "systemctl", "reload-or-restart", "postfix"); err != nil {
		return nil, err
	}
	_, err = run(ctx, "", "systemctl", "reload-or-restart", "dovecot")
	return nil, err
}

type mailGone struct {
	Domain string `json:"domain"`
	Local  string `json:"local"` // empty: the whole domain
}

func (m mailGone) Validate() error {
	if !spec.Domain(m.Domain) || m.Local != "" && !spec.Local(m.Local) {
		return fmt.Errorf("invalid email address")
	}
	return nil
}

const oldMail = "/var/vmail-deleted"

// mailForget moves the messages of a deleted mailbox or domain away, so that
// the next owner of the address never sees them. They are kept for 30 days.
func mailForget(ctx context.Context, m mailGone) (any, error) {
	if err := os.MkdirAll(oldMail, 0o700); err != nil {
		return nil, err
	}
	now := time.Now().Unix()
	if es, err := os.ReadDir(oldMail); err == nil {
		for _, e := range es {
			at, _, _ := strings.Cut(e.Name(), "_")
			if t, err := strconv.ParseInt(at, 10, 64); err == nil && now-t > 30*86400 {
				os.RemoveAll(filepath.Join(oldMail, e.Name()))
			}
		}
	}
	name := m.Domain
	if m.Local != "" {
		name = m.Local + "@" + m.Domain
	}
	to := filepath.Join(oldMail, fmt.Sprintf("%d_%s", now, name))
	if _, err := os.Stat(to); err == nil { // deleted twice within one second
		to += "_2"
	}
	err := os.Rename(filepath.Join("/var/vmail", m.Domain, m.Local), to)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	return nil, err
}

type domainReq struct {
	Domain string `json:"domain"`
}

func (d domainReq) Validate() error {
	if !spec.Domain(d.Domain) {
		return fmt.Errorf("invalid domain name")
	}
	return nil
}

// mailDKIM makes the signing key for a domain once and returns its DNS value.
func mailDKIM(ctx context.Context, d domainReq) (any, error) {
	path := "/var/lib/rspamd/dkim/" + d.Domain + ".dkim.key"
	var key *rsa.PrivateKey
	if b, err := os.ReadFile(path); err == nil {
		block, _ := pem.Decode(b)
		if block == nil {
			return nil, fmt.Errorf("the signing key for %s is damaged", d.Domain)
		}
		k, err := x509.ParsePKCS8PrivateKey(block.Bytes)
		if err != nil {
			return nil, err
		}
		key = k.(*rsa.PrivateKey)
	} else {
		k, err := rsa.GenerateKey(rand.Reader, 2048)
		if err != nil {
			return nil, err
		}
		der, _ := x509.MarshalPKCS8PrivateKey(k)
		ru, err := user.Lookup("_rspamd")
		if err != nil {
			return nil, err
		}
		uid, _ := strconv.Atoi(ru.Uid)
		os.MkdirAll("/var/lib/rspamd/dkim", 0o755)
		if err := writeFile(path, string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})), 0o400); err != nil {
			return nil, err
		}
		if err := os.Chown(path, uid, 0); err != nil {
			return nil, err
		}
		key = k
	}
	pub, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		return nil, err
	}
	return map[string]string{"txt": "v=DKIM1; k=rsa; p=" + base64.StdEncoding.EncodeToString(pub)}, nil
}
