// Copyright (C) 2026 Marwan Shokry
// SPDX-License-Identifier: AGPL-3.0-only. Additional terms: see NOTICE

package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"

	"hostpanel/internal/spec"
)

/* Staging copies. The files are copied by the customer's own user inside a
   container that sees only these websites, so a link in them leads nowhere.
   They go to a folder of root first, where nobody can change them while the
   panel edits the settings in them. */

// Files with the settings of one website. The live website keeps its own.
const settingsFiles = "wp-config.php public/wp-config.php .env .env.local .env.production .env.production.local public/.env"

const copyScript = `set -e
cd /from
for f in * .[!.]* ..?*; do
  if [ -e "$f" ] || [ -L "$f" ]; then [ "$f" = .home ] || cp -a -- "$f" /to/; fi
done
if [ -d /live ]; then
  cp -a /live/.home /to/
  for f in ` + settingsFiles + `; do
    if [ -e "/live/$f" ]; then rm -f "/to/$f"; cp -a "/live/$f" "/to/$f"; fi
  done
  # what visitors added to the live website since the copy was made
  for d in public/wp-content/uploads storage/app; do
    if [ -d "/live/$d" ] && [ -d "/to/$d" ]; then
      cd "/live/$d"
      find . -type d -exec sh -c 'for d; do [ -d "$0/$d" ] || mkdir "$0/$d"; done' "/to/$d" {} +
      find . ! -type d -exec sh -c 'for f; do [ -e "$0/$f" ] || cp -a "$f" "$0/$f"; done' "/to/$d" {} +
    fi
  done
else mkdir /to/.home; fi
`

// inside runs a program as the customer in a container without a network.
func inside(ctx context.Context, s spec.Site, uid, gid int, image, entry string, volumes []string, args ...string) (string, error) {
	a := []string{"run", "--rm", "--network=none", "--read-only", "--tmpfs=/tmp:mode=1777", "--cap-drop=all", "--security-opt=no-new-privileges",
		"--user", fmt.Sprintf("%d:%d", uid, gid), "-e", "HOME=/tmp", "--entrypoint=" + entry}
	for _, v := range volumes {
		a = append(a, "-v", v)
	}
	if os.Getenv("PANEL_TEST_NO_LIMITS") == "1" {
		a = append(a, "--pids-limit=0")
	}
	return run(ctx, "", "podman", append(append(a, image), args...)...)
}

func siteCopy(ctx context.Context, c spec.Copy) (any, error) {
	uid, gid, err := lookup(c.To.Username)
	if err != nil {
		return nil, err
	}
	home := filepath.Join(dataRoot, c.To.Username)
	if err := fits(ctx, siteDir(c.From), c.Room); err != nil {
		return nil, err
	}
	tmp := filepath.Join(home, fmt.Sprintf(".restore-%d", c.To.ID))
	if err := os.RemoveAll(tmp); err != nil {
		return nil, err
	}
	if err := os.Mkdir(tmp, 0o700); err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	fresh := tmp + "/new"
	if err := os.Mkdir(fresh, 0o750); err != nil {
		return nil, err
	}
	if err := os.Lchown(fresh, uid, gid); err != nil {
		return nil, err
	}
	image := siteImage(c.To)
	if c.To.Kind == "static" && !onApache() {
		image = imgNginx
	}
	vols := []string{siteDir(c.From) + ":/from:ro", fresh + ":/to"}
	if c.Live {
		vols = append(vols, siteDir(c.To)+":/live:ro")
	}
	if _, err := inside(ctx, c.To, uid, gid, image, "sh", vols, "-c", copyScript); err != nil {
		return nil, fmt.Errorf("the files could not be copied: %w", err)
	}
	root, err := os.OpenRoot(fresh)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	root.Remove("bootstrap/cache/config.php") // Laravel's copy of the old settings
	if wp := settings(root, "public/wp-config.php"); reMultisite.MatchString(wp) {
		return nil, errors.New("a WordPress network of several websites cannot be copied yet")
	}
	if !c.Live {
		if err := resettle(root, c); err != nil {
			return nil, err
		}
	}
	left := naming(root, c.Others)
	if c.Live {
		if len(left) > 0 {
			return nil, fmt.Errorf("nothing was changed: these files name the database of the staging copy, so the live website would use it: %s. Read the name from a .env file instead, which stays different on each website", strings.Join(left, ", "))
		}
		return map[string][]string{"left": left}, putLive(ctx, c, tmp, uid, gid)
	}
	for _, p := range c.Databases {
		if err := loadDB(ctx, p.To, from(p.From)); err != nil {
			return nil, fmt.Errorf("the database could not be copied: %w", err)
		}
	}
	if err := readdress(ctx, c, fresh, uid, gid); err != nil {
		return nil, err
	}
	if c.To.Custom {
		b, err := os.ReadFile(customConf(c.From))
		if err != nil {
			return nil, err
		}
		if err := writeFile(customConf(c.To), string(b), 0o644); err != nil {
			return nil, err
		}
	}
	if len(left) > 0 { // it could write into the live database, so it stays off
		c.To.Suspended = true
	}
	return map[string][]string{"left": left}, swapSite(ctx, c.To, tmp)
}

// putLive changes the live website's database, address by address, and then
// its files. If anything fails, the database it had comes back.
func putLive(ctx context.Context, c spec.Copy, tmp string, uid, gid int) (err error) {
	saved := []func(){}
	defer func() {
		if err != nil {
			for _, back := range saved {
				back()
			}
			siteApply(context.WithoutCancel(ctx), c.To)
		}
	}()
	if len(c.Databases) > 0 {
		for _, u := range []string{"-editor", "-web", ""} {
			run(ctx, "", "systemctl", "stop", c.To.Unit()+u+".service")
		}
	}
	for i, p := range c.Databases {
		file, args := fmt.Sprintf("%s/db%d", tmp, i), pgDump(p.To.Name)
		if p.To.Kind == "mysql" {
			args = mysqlDump(p.To.Name)
		}
		if err := dump(ctx, file, args...); err != nil {
			return err
		}
		saved = append(saved, func() {
			loadDB(context.WithoutCancel(ctx), p.To, func(ctx context.Context) *exec.Cmd { return exec.CommandContext(ctx, "cat", file) })
		})
		if err := loadDB(ctx, p.To, from(p.From)); err != nil {
			return fmt.Errorf("the database could not be copied: %w", err)
		}
	}
	if len(c.Databases) > 0 {
		if err := readdress(ctx, c, tmp+"/new", uid, gid); err != nil {
			return err
		}
	}
	return swapSite(ctx, c.To, tmp)
}

// fits checks that a copy of a folder has a place.
func fits(ctx context.Context, dir string, room int64) error {
	out, err := exec.CommandContext(ctx, "du", "-sB1", "--exclude=.home", dir).Output()
	if err != nil && len(out) == 0 {
		return err
	}
	var size int64
	fmt.Sscan(string(out), &size)
	if room > 0 && size > room {
		return errors.New("the package does not have enough storage left for a copy of this website")
	}
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return err
	}
	if int64(st.Bavail)*st.Bsize-size < 1<<30 {
		return errors.New("the server does not have enough storage left for a copy of this website")
	}
	return nil
}

func from(d spec.Database) source {
	args := pgDump(d.Name)
	if d.Kind == "mysql" {
		args = mysqlDump(d.Name)
	}
	return func(ctx context.Context) *exec.Cmd { return exec.CommandContext(ctx, args[0], args[1:]...) }
}

func loadDB(ctx context.Context, d spec.Database, s source) error {
	if d.Kind == "mysql" {
		return loadMySQL(ctx, d.Username, d.Name, s)
	}
	return loadPostgres(ctx, d.Username, d.Name, s)
}

/* ---- settings in the files ---- */

var (
	reMultisite = regexp.MustCompile(`(?im)^\s*define\s*\(\s*['"]MULTISITE['"]\s*,\s*true`)
	reWPAddress = regexp.MustCompile(`(?m)^.*['"](WP_HOME|WP_SITEURL|COOKIE_DOMAIN)['"].*$`)
	reEnvLine   = regexp.MustCompile(`(?m)^([ \t]*(?:export[ \t]+)?)([A-Za-z_][A-Za-z0-9_]*)([ \t]*=[ \t]*)([^\r\n]*)`)
	reEnvEnd    = regexp.MustCompile(`(DATABASE|DBNAME|USERNAME|NAME|USER|DB)$`)
)

// settings reads a small regular file. Links that leave the folder are refused.
func settings(root *os.Root, name string) string {
	st, err := root.Lstat(name)
	if err != nil || !st.Mode().IsRegular() || st.Size() > 1<<20 {
		return ""
	}
	b, _ := root.ReadFile(name)
	return string(b)
}

// resettle gives a copy its own databases and its own address.
func resettle(root *os.Root, c spec.Copy) error {
	for _, name := range strings.Fields(settingsFiles) {
		old := settings(root, name)
		if old == "" {
			continue
		}
		change := envFor
		if strings.HasSuffix(name, ".php") {
			change = wpConfigFor
		}
		if text := change(old, c); text != old {
			if err := root.WriteFile(name, []byte(text), 0o640); err != nil {
				return err
			}
		}
	}
	return nil
}

func wpConfigFor(text string, c spec.Copy) string {
	value := func(key string) *regexp.Regexp {
		return regexp.MustCompile(`(?m)^(\s*define\s*\(\s*['"]` + key + `['"]\s*,\s*)(?:'([^'\\]*)'|"([^"\\]*)")`)
	}
	m := value("DB_NAME").FindStringSubmatch(text)
	for _, p := range c.Databases {
		if m == nil || p.From.Kind != "mysql" || m[2]+m[3] != p.From.Name {
			continue
		}
		for k, v := range map[string]string{"DB_NAME": p.To.Name, "DB_USER": p.To.Name, "DB_PASSWORD": p.To.Password, "DB_HOST": "localhost"} {
			text = value(k).ReplaceAllString(text, "${1}'"+v+"'")
		}
		break
	}
	return reWPAddress.ReplaceAllStringFunc(text, func(l string) string { return moved(l, c) })
}

func envFor(text string, c spec.Copy) string {
	secret := map[string]spec.Database{} // start of a name, such as DB_: its new database
	text = reEnvLine.ReplaceAllStringFunc(text, func(l string) string {
		m := reEnvLine.FindStringSubmatch(l)
		v := moved(m[4], c)
		for _, p := range c.Databases {
			if strings.Trim(strings.TrimSpace(v), `"'`) == p.From.Name {
				v = strings.Replace(v, p.From.Name, p.To.Name, 1)
				secret[reEnvEnd.ReplaceAllString(m[2], "")] = p.To
			}
			old := regexp.QuoteMeta(p.From.Name)
			// an address such as postgres://name:password@host/name
			v = regexp.MustCompile(`://`+old+`:[^@\s"']*@`).ReplaceAllString(v, "://"+p.To.Name+":"+p.To.Password+"@")
			v = regexp.MustCompile(`/`+old+`\b`).ReplaceAllString(v, "/"+p.To.Name)
			v = regexp.MustCompile(`\b(dbname|user)=`+old+`\b`).ReplaceAllString(v, "${1}="+p.To.Name)
		}
		return m[1] + m[2] + m[3] + v
	})
	return reEnvLine.ReplaceAllStringFunc(text, func(l string) string {
		m := reEnvLine.FindStringSubmatch(l)
		for start, d := range secret {
			if m[2] == start+"PASSWORD" || m[2] == start+"PASS" || m[2] == start+"PWD" {
				return m[1] + m[2] + m[3] + d.Password
			}
			if m[2] == start+"USERNAME" || m[2] == start+"USER" {
				return m[1] + m[2] + m[3] + d.Name
			}
		}
		return l
	})
}

// address finds a website's address where a word does not go on after it, so
// shop.com is not found in shop.com.eg. The slashes may be written as \/.
func address(domain string) string {
	return `(\\?/\\?/)(?:www\.)?` + regexp.QuoteMeta(domain) + `(?![\w-]|\.\w)`
}

// moved writes the new address in one line of settings.
func moved(line string, c spec.Copy) string {
	if c.From.Domain == c.To.Domain {
		return line
	}
	re := regexp.MustCompile(`(https?:)?//(www\.)?` + regexp.QuoteMeta(c.From.Domain) + `(\.?[\w-])?`)
	line = re.ReplaceAllStringFunc(line, func(s string) string {
		m := re.FindStringSubmatch(s)
		if m[3] != "" { // another, longer name
			return s
		}
		if m[1] != "" {
			m[1] = scheme(c) + ":"
		}
		return m[1] + "//" + c.To.Domain
	})
	return regexp.MustCompile(`(['"=]\.?)`+regexp.QuoteMeta(c.From.Domain)+`(['"]|$)`).ReplaceAllString(line, "${1}"+c.To.Domain+"${2}")
}

func scheme(c spec.Copy) string {
	if c.HTTPS {
		return "https"
	}
	return "http"
}

// naming lists the files that name one of these databases.
func naming(root *os.Root, dbs []string) []string {
	left := []string{}
	if len(dbs) == 0 {
		return left
	}
	quoted := []string{}
	for _, d := range dbs {
		quoted = append(quoted, regexp.QuoteMeta(d))
	}
	re := regexp.MustCompile(`\b(` + strings.Join(quoted, "|") + `)\b`)
	skipDir := map[string]bool{"node_modules": true, "vendor": true, ".git": true, ".venv": true, ".home": true, "uploads": true, "wp-admin": true, "wp-includes": true, "__pycache__": true}
	skipExt := []string{".log", ".sql", ".md", ".txt", ".html", ".css", ".svg", ".map"}
	fs.WalkDir(root.FS(), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || len(left) == 10 {
			return nil
		}
		if d.IsDir() {
			if skipDir[d.Name()] {
				return fs.SkipDir
			}
			return nil
		}
		if d.Type().IsRegular() && !slices.Contains(skipExt, filepath.Ext(p)) && re.MatchString(settings(root, p)) {
			left = append(left, p)
		}
		return nil
	})
	return left
}

// readdress writes the new address everywhere in a WordPress database. WP-CLI
// does it, because lengths of texts are saved beside them.
func readdress(ctx context.Context, c spec.Copy, dir string, uid, gid int) error {
	if c.To.Kind != "wordpress" {
		return nil
	}
	for _, x := range [][2]string{
		{`https?:` + address(c.From.Domain), scheme(c) + `:${1}` + c.To.Domain},
		{`(?<!:)` + address(c.From.Domain), `${1}` + c.To.Domain},
	} {
		if _, err := wp(ctx, c.To, dir, uid, gid, "search-replace", x[0], x[1], "--regex", "--regex-delimiter=#", "--all-tables-with-prefix", "--skip-columns=guid", "--report-changed-only"); err != nil {
			return fmt.Errorf("the address inside the database could not be changed: %w", err)
		}
	}
	return nil
}

// wp runs WP-CLI as the customer, without the website's plugins and themes.
func wp(ctx context.Context, s spec.Site, dir string, uid, gid int, args ...string) (string, error) {
	return inside(ctx, s, uid, gid, siteImage(s), "php", []string{dir + ":/site", "/run/mysqld:/run/mysqld:ro", stateDir + "/php.ini:/usr/local/etc/php/conf.d/panel.ini:ro", wpCLI + ":/wp.phar:ro"},
		append([]string{"-d", "memory_limit=512M", "/wp.phar", "--path=/site/public", "--skip-plugins", "--skip-themes", "--no-color"}, args...)...)
}

const wpCLI = "/usr/local/lib/panel/wp-cli.phar"
