// Copyright (C) 2026 Marwan Shokry
// SPDX-License-Identifier: AGPL-3.0-only. Additional terms: see NOTICE

package main

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"hostpanel/internal/spec"
)

/* Bringing an account over from cPanel. The backup comes from another server,
   so nothing in it is trusted: root only reads it as a stream and splits it.
   Website files are unpacked by the customer inside a container, and data goes
   into a database with that database's own rights. */

const importDir = "/var/lib/panel-import"

func importWork(id int64) string { return fmt.Sprintf("%s/work-%d", importDir, id) }

func freeBytes(dir string) int64 {
	var st syscall.Statfs_t
	if syscall.Statfs(dir, &st) != nil {
		return 0
	}
	return int64(st.Bavail) * st.Bsize
}

// importPut saves an uploaded backup.
func importPut(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.URL.Query().Get("id"), 10, 64)
	if err != nil || id <= 0 {
		reply(w, 400, map[string]string{"error": "invalid upload"})
		return
	}
	err = func() error {
		if err := os.MkdirAll(importDir, 0o700); err != nil {
			return err
		}
		es, _ := os.ReadDir(importDir)
		for _, e := range es { // uploads that nobody used
			st, err := e.Info()
			if err == nil && time.Since(st.ModTime()) > 3*24*time.Hour && (strings.HasPrefix(e.Name(), "upload-") || strings.HasPrefix(e.Name(), "work-")) {
				os.RemoveAll(filepath.Join(importDir, e.Name()))
			}
		}
		if r.ContentLength > freeBytes(importDir)-2<<30 {
			return errors.New("the server does not have enough storage for this file")
		}
		to := fmt.Sprintf("%s/upload-%d.tar.gz", importDir, id)
		f, err := os.OpenFile(to, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
		if err != nil {
			return err
		}
		defer f.Close()
		left := freeBytes(importDir) - 1<<30
		n, err := io.Copy(f, io.LimitReader(r.Body, left))
		if err == nil && n == left {
			err = errors.New("the server does not have enough storage for this file")
		}
		if err == nil {
			err = f.Close()
		}
		if err != nil {
			os.Remove(to)
		}
		return err
	}()
	if err != nil {
		reply(w, 400, map[string]string{"error": err.Error()})
		return
	}
	reply(w, 200, map[string]bool{"ok": true})
}

// importFiles lists the backups that the owner put on the server.
func importFiles(context.Context, struct{}) (any, error) {
	type file struct {
		Name  string `json:"name"`
		Bytes int64  `json:"bytes"`
	}
	out := []file{}
	es, _ := os.ReadDir(importDir)
	for _, e := range es {
		if st, err := e.Info(); err == nil && st.Mode().IsRegular() && spec.ImportFile(e.Name()) && !strings.HasPrefix(e.Name(), "upload-") {
			out = append(out, file{e.Name(), st.Size()})
		}
	}
	return map[string]any{"folder": importDir, "files": out}, nil
}

// walk reads a backup from start to end. Names come without the first folder.
func walk(ctx context.Context, name string, fn func(string, *tar.Header, io.Reader) error) error {
	f, err := os.Open(filepath.Join(importDir, name))
	if err != nil {
		return err
	}
	defer f.Close()
	b := bufio.NewReaderSize(f, 1<<20)
	var r io.Reader = b
	if m, _ := b.Peek(2); bytes.Equal(m, []byte{0x1f, 0x8b}) {
		z, err := gzip.NewReader(b)
		if err != nil {
			return err
		}
		defer z.Close()
		r = z
	}
	var read func(r io.Reader, top string) error
	read = func(r io.Reader, top string) error {
		t := tar.NewReader(r)
		for {
			h, err := t.Next()
			if err == io.EOF {
				return nil
			}
			if err != nil {
				return fmt.Errorf("the file is damaged or is not a backup of cPanel: %w", err)
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			p := strings.TrimPrefix(path.Clean("/"+h.Name), "/")
			if top == "" {
				_, p, _ = strings.Cut(p, "/")
			} else {
				p = path.Join(top, p)
			}
			if p == "homedir.tar" && top == "" { // some backups have the home folder as a file in the file
				if err := read(t, "homedir"); err != nil {
					return err
				}
				continue
			}
			if p == "" || strings.ContainsAny(p, "\x00\n\r") {
				continue
			}
			if err := fn(p, h, t); err != nil {
				return err
			}
		}
	}
	return read(r, "")
}

/* ---- what is in it ---- */

// simpleYAML reads the small part of YAML that cPanel uses in these files:
// top-level values, lists and maps of texts.
func simpleYAML(b string) (vals map[string]string, lists map[string][]string, maps map[string]map[string]string) {
	vals, lists, maps = map[string]string{}, map[string][]string{}, map[string]map[string]string{}
	key := ""
	text := func(s string) string { return strings.Trim(strings.TrimSpace(s), `"'`) }
	for _, l := range strings.Split(b, "\n") {
		l = strings.TrimRight(l, "\r ")
		if l == "" || l == "---" || strings.HasPrefix(l, "#") {
			continue
		}
		if x := strings.TrimLeft(l, " "); strings.HasPrefix(x, "- ") {
			lists[key] = append(lists[key], text(x[2:]))
			continue
		}
		k, v, ok := strings.Cut(l, ":")
		if !ok {
			continue
		}
		if l[0] == ' ' {
			if maps[key] == nil {
				maps[key] = map[string]string{}
			}
			maps[key][text(k)] = text(v)
			continue
		}
		key = text(k)
		vals[key] = text(v)
	}
	return
}

var (
	reGrant   = regexp.MustCompile("(?i)GRANT .* ON `((?:[^`]|``)+)`\\.(?:\\*|`[^`]*`) TO '([^']+)'")
	reZone    = regexp.MustCompile(`(?i)^(\S+)\s+(?:\d+\s+)?(?:IN\s+)?(MX|TXT|CNAME|SRV|CAA)\s+(.+)$`)
	reEaPHP   = regexp.MustCompile(`^(?:ea|alt)-php([5-9])([0-9]{1,2})$`)
	reOldHash = regexp.MustCompile(`^\$[56]\$`)
)

func importLook(ctx context.Context, in spec.Import) (any, error) {
	type use struct {
		bytes int64
		count int
	}
	text, wp, sizes := map[string]string{}, map[string]bool{}, map[string]int64{}
	dbs, boxes := map[string]int64{}, map[string]*use{}
	var psql []string
	out := spec.Imported{Sites: []spec.ImportSite{}, DBs: []spec.ImportDB{}, Boxes: []spec.ImportBox{}, Notes: []spec.Note{}}
	files := 0
	err := walk(ctx, in.File, func(p string, h *tar.Header, r io.Reader) error {
		files++
		out.Bytes += h.Size
		dir, rest, _ := strings.Cut(p, "/")
		reg := h.Typeflag == tar.TypeReg
		switch {
		case reg && h.Size < 1<<20 && len(text) < 5000 && (dir == "userdata" || dir == "cp" || dir == "dnszones" || dir == "cron" || dir == "va" || p == "mysql.sql" || p == "homedir_paths" || dir == "homedir" && strings.HasPrefix(rest, "etc/") && slices.Contains([]string{"shadow", "quota"}, path.Base(p))):
			b, err := io.ReadAll(r)
			text[p] = string(b)
			return err
		case dir == "mysql" && reg && strings.HasSuffix(rest, ".sql") && spec.Theirname(strings.TrimSuffix(rest, ".sql")):
			dbs[strings.TrimSuffix(rest, ".sql")] = h.Size
		case dir == "psql" && reg && strings.HasSuffix(rest, ".tar"):
			psql = append(psql, strings.TrimSuffix(rest, ".tar"))
		case dir == "homedir" && strings.HasPrefix(rest, "mail/"):
			if x := strings.Split(rest, "/"); reg && len(x) >= 5 && (x[len(x)-2] == "cur" || x[len(x)-2] == "new") && spec.Address(x[2]+"@"+x[1]) {
				u := boxes[x[2]+"@"+x[1]]
				if u == nil {
					u = &use{}
					boxes[x[2]+"@"+x[1]] = u
				}
				u.bytes += h.Size
				u.count++
			}
		case dir == "homedir" && reg:
			for d := path.Dir(rest); d != "." && len(sizes) < 200000; d = path.Dir(d) {
				sizes[d] += h.Size
			}
			if path.Base(rest) == "wp-config.php" {
				wp[path.Dir(rest)] = true
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	for p := range text {
		if x, ok := strings.CutPrefix(p, "cp/"); ok && !strings.Contains(x, "/") {
			out.Username = x
		}
	}
	main, haveMain := text["userdata/main"]
	if !haveMain {
		return nil, errors.New("this is not a full backup of a cPanel account. Make one in cPanel under Backup, Download a Full Account Backup")
	}
	vals, lists, maps := simpleYAML(main)
	home := strings.TrimSpace(strings.Split(text["homedir_paths"], "\n")[0])
	alias := map[string]bool{}
	for _, sub := range maps["addon_domains"] {
		alias[sub] = true
	}
	add := func(domain, file string) {
		v, _, _ := simpleYAML(text["userdata/"+file])
		h := v["homedir"]
		if h == "" {
			h = home
		}
		root := strings.TrimPrefix(v["documentroot"], strings.TrimRight(h, "/")+"/")
		if root == "" && file == vals["main_domain"] {
			root = "public_html"
		}
		domain = strings.ToLower(domain)
		if !spec.Domain(domain) || !spec.Root(root) {
			out.Notes = append(out.Notes, spec.Note{Title: "This domain cannot be brought over", Lines: []string{domain}})
			return
		}
		s := spec.ImportSite{Domain: domain, Root: root, Kind: "php", Bytes: sizes[root]}
		if wp[root] {
			s.Kind = "wordpress"
		}
		if m := reEaPHP.FindStringSubmatch(v["phpversion"]); m != nil {
			s.PHP = m[1] + "." + m[2]
		}
		out.Sites = append(out.Sites, s)
	}
	add(vals["main_domain"], vals["main_domain"])
	for d, sub := range maps["addon_domains"] {
		add(d, sub)
	}
	for _, sub := range lists["sub_domains"] {
		if !alias[sub] && !strings.HasPrefix(sub, "*") {
			add(sub, sub)
		}
	}
	slices.SortFunc(out.Sites[min(1, len(out.Sites)):], func(a, b spec.ImportSite) int { return strings.Compare(a.Domain, b.Domain) })

	users := map[string][]string{}
	for _, m := range reGrant.FindAllStringSubmatch(text["mysql.sql"], -1) {
		db := strings.ReplaceAll(m[1], `\`, "")
		if !slices.Contains(users[db], m[2]) && m[2] != out.Username {
			users[db] = append(users[db], m[2])
		}
	}
	for n, size := range dbs {
		out.DBs = append(out.DBs, spec.ImportDB{Name: n, Users: append([]string{}, users[n]...), Bytes: size})
	}
	slices.SortFunc(out.DBs, func(a, b spec.ImportDB) int { return strings.Compare(a.Name, b.Name) })

	// mailboxes exist in the list of passwords, also when they are empty
	for p, body := range text {
		x := strings.Split(p, "/")
		if len(x) != 4 || x[3] != "shadow" {
			continue
		}
		quota := map[string]int{}
		for _, l := range strings.Split(text[strings.Join(x[:3], "/")+"/quota"], "\n") {
			n, v, _ := strings.Cut(strings.TrimSpace(l), ":")
			if b, err := strconv.ParseInt(v, 10, 64); err == nil && b > 0 {
				quota[n] = int(min(b>>20, 102400))
			}
		}
		for _, l := range strings.Split(body, "\n") {
			f := strings.Split(strings.TrimSpace(l), ":")
			addr := strings.ToLower(f[0]) + "@" + x[2]
			if len(f) < 2 || !spec.Address(addr) {
				continue
			}
			b := spec.ImportBox{Address: addr, QuotaMB: quota[f[0]]}
			if u := boxes[f[0]+"@"+x[2]]; u != nil {
				b.Bytes, b.Messages = u.bytes, u.count
			}
			if b.QuotaMB == 0 {
				b.QuotaMB = 1024
			}
			b.QuotaMB = max(b.QuotaMB, int(b.Bytes>>20)+100)
			if reOldHash.MatchString(f[1]) && spec.MailHash(f[1]) {
				b.Hash = f[1]
			}
			out.Boxes = append(out.Boxes, b)
		}
	}
	slices.SortFunc(out.Boxes, func(a, b spec.ImportBox) int { return strings.Compare(a.Address, b.Address) })

	note := func(title string, lines []string) {
		if len(lines) > 0 {
			slices.Sort(lines)
			out.Notes = append(out.Notes, spec.Note{Title: title, Lines: lines[:min(len(lines), 100)]})
		}
	}
	note("Parked domains: add each one as a website, or point it to the main one", lists["parked_domains"])
	note("PostgreSQL databases: bring them with an export and an import", psql)
	var cron, fwd, dns, other []string
	for p, body := range text {
		for _, l := range strings.Split(body, "\n") {
			l = strings.TrimSpace(l)
			switch {
			case strings.HasPrefix(p, "cron/") && l != "" && l[0] != '#' && l[0] >= '*' && l[0] <= '9' || strings.HasPrefix(p, "cron/") && strings.HasPrefix(l, "@"):
				cron = append(cron, l)
			case strings.HasPrefix(p, "va/") && l != "" && l[0] != '*' && l[0] != '#' && strings.Contains(l, ":"):
				fwd = append(fwd, l)
			case strings.HasPrefix(p, "dnszones/"):
				m := reZone.FindStringSubmatch(l)
				if m == nil {
					continue
				}
				n, zone := strings.ToLower(m[1]), strings.TrimSuffix(path.Base(p), ".db")
				first, _, _ := strings.Cut(n, ".")
				usual := slices.Contains([]string{"www", "mail", "ftp", "webmail", "cpanel", "whm", "webdisk", "autodiscover", "autoconfig", "cpcontacts", "cpcalendars", "default", "_dmarc", "_cpanel-dcv-test-record", "_autodiscover", "_caldav", "_carddav", "_caldavs", "_carddavs"}, first)
				own := strings.EqualFold(m[2], "MX") && strings.Contains(strings.ToLower(m[3]), zone) || strings.EqualFold(m[2], "TXT") && strings.Contains(m[3], "v=spf1")
				if !usual && !own {
					dns = append(dns, zone+": "+l)
				}
			}
		}
	}
	note("Scheduled jobs: make them again under Jobs and workers, the folders have changed", cron)
	note("Forwarded addresses: the panel does not have these yet", fwd)
	note("DNS records of other services: add them under DNS", dns)
	known := []string{"mail", "etc", "logs", "access-logs", "ssl", "tmp", "public_ftp", "cache", "perl5", "www", "lscache", "public_html", "softaculous_backups"}
	for d, n := range sizes {
		if strings.Contains(d, "/") || strings.HasPrefix(d, ".") || slices.Contains(known, d) || slices.ContainsFunc(out.Sites, func(s spec.ImportSite) bool { return s.Root == d || strings.HasPrefix(s.Root, d+"/") }) {
			continue
		}
		other = append(other, fmt.Sprintf("%s (%d MB)", d, n>>20))
	}
	note("Folders outside the websites: copy them by hand if a website needs them", other)
	return out, nil
}

/* ---- splitting it ---- */

// importUnpack splits the backup into one file for each website and database,
// and one folder for each mailbox.
func importUnpack(ctx context.Context, in spec.Import) (any, error) {
	work := importWork(in.ID)
	if err := os.RemoveAll(work); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(work, 0o700); err != nil {
		return nil, err
	}
	type pack struct {
		f *os.File
		t *tar.Writer
	}
	packs := make([]pack, len(in.Sites))
	for i := range in.Sites {
		f, err := os.OpenFile(fmt.Sprintf("%s/site-%d.tar", work, i), os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		packs[i] = pack{f, tar.NewWriter(f)}
	}
	// site finds the website a file belongs to: the one with the longest folder
	site := func(p string) (int, string) {
		best, rest := -1, ""
		for i, s := range in.Sites {
			if r, ok := strings.CutPrefix(p, s.Root+"/"); ok && (best < 0 || len(s.Root) > len(in.Sites[best].Root)) {
				best, rest = i, r
			}
		}
		return best, rest
	}
	seen := int64(0)
	err := walk(ctx, in.File, func(p string, h *tar.Header, r io.Reader) error {
		if seen += h.Size; seen > 256<<20 {
			seen = 0
			if freeBytes(work) < 2<<30 {
				return errors.New("the server does not have enough storage left")
			}
		}
		dir, rest, _ := strings.Cut(p, "/")
		if dir == "mysql" && h.Typeflag == tar.TypeReg {
			i := slices.IndexFunc(in.DBs, func(d spec.ImportDB) bool { return d.Name+".sql" == rest })
			if i < 0 {
				return nil
			}
			return save(fmt.Sprintf("%s/db-%d.sql", work, i), r)
		}
		if dir != "homedir" {
			return nil
		}
		if x := strings.Split(rest, "/"); x[0] == "mail" {
			if h.Typeflag != tar.TypeReg || len(x) < 5 {
				return nil
			}
			kind := x[len(x)-2]
			i := slices.IndexFunc(in.Boxes, func(b spec.ImportBox) bool { return b.Address == strings.ToLower(x[2])+"@"+x[1] })
			if i < 0 || kind != "cur" && kind != "new" || len(x) > 6 || len(x) == 6 && !strings.HasPrefix(x[3], ".") {
				return nil
			}
			folder := ".INBOX" // cPanel keeps the inbox in the main folder, Dovecot here does not
			if len(x) == 6 {
				folder = x[3]
			}
			to := filepath.Join(fmt.Sprintf("%s/mail-%d", work, i), folder, kind, x[len(x)-1])
			if err := os.MkdirAll(filepath.Dir(to), 0o700); err != nil {
				return err
			}
			if err := save(to, r); err != nil {
				return err
			}
			return os.Chtimes(to, h.ModTime, h.ModTime)
		}
		i, name := site(rest)
		if i < 0 {
			return nil
		}
		n := &tar.Header{Typeflag: h.Typeflag, Name: name, Size: h.Size, Mode: h.Mode & 0o777, ModTime: h.ModTime, Format: tar.FormatPAX}
		switch h.Typeflag {
		case tar.TypeReg:
			n.Mode |= 0o600
		case tar.TypeDir:
			n.Mode |= 0o700
			n.Name += "/"
		case tar.TypeSymlink:
			n.Linkname = h.Linkname
		case tar.TypeLink:
			_, l, _ := strings.Cut(strings.TrimPrefix(path.Clean("/"+h.Linkname), "/"), "/")
			j, to := site(strings.TrimPrefix(l, "homedir/"))
			if j != i {
				return nil
			}
			n.Linkname = to
		default:
			return nil
		}
		if err := packs[i].t.WriteHeader(n); err != nil {
			return err
		}
		if h.Typeflag == tar.TypeReg {
			_, err := io.Copy(packs[i].t, r)
			return err
		}
		return nil
	})
	for _, p := range packs {
		if e := p.t.Close(); err == nil {
			err = e
		}
		if e := p.f.Close(); err == nil {
			err = e
		}
	}
	if err != nil {
		os.RemoveAll(work)
	}
	return nil, err
}

func save(to string, r io.Reader) error {
	f, err := os.OpenFile(to, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := io.Copy(f, r); err != nil {
		return err
	}
	return f.Close()
}

/* ---- putting it in place ---- */

func importDB(ctx context.Context, in spec.Import) (any, error) {
	if err := in.Database.Validate(); err != nil || in.Database.Kind != "mysql" {
		return nil, errors.New("invalid database")
	}
	file := fmt.Sprintf("%s/db-%d.sql", importWork(in.ID), in.N)
	if _, err := os.Stat(file); err != nil {
		return nil, errors.New("this database is not in the backup")
	}
	return nil, loadMySQL(ctx, in.Database.Username, in.Database.Name, func(ctx context.Context) *exec.Cmd { return exec.CommandContext(ctx, "cat", file) })
}

func importMail(ctx context.Context, in spec.Import) (any, error) {
	if in.Mailbox == "" {
		return nil, errors.New("invalid mailbox")
	}
	local, domain, _ := strings.Cut(in.Mailbox, "@")
	tmp, box := fmt.Sprintf("%s/mail-%d", importWork(in.ID), in.N), filepath.Join("/var/vmail", domain, local)
	n, err := addMail(tmp, box)
	if err != nil || n == 0 {
		return map[string]int{"added": n}, err
	}
	// Mail programs show only the folders that are subscribed to.
	list := "V\t2\n\n"
	es, _ := os.ReadDir(tmp)
	for _, e := range es {
		list += strings.ReplaceAll(strings.TrimPrefix(e.Name(), "."), ".", "\t") + "\n"
	}
	vm, err := os.Stat("/var/vmail")
	if err != nil {
		return nil, err
	}
	file := box + "/Maildir/subscriptions"
	f, err := os.OpenFile(file, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if errors.Is(err, os.ErrExist) {
		return map[string]int{"added": n}, nil
	} else if err != nil {
		return nil, err
	}
	defer f.Close()
	if _, err := f.WriteString(list); err != nil {
		return nil, err
	}
	return map[string]int{"added": n}, ownAs(file, vm)
}

var reHandler = regexp.MustCompile(`(?s)# php -- BEGIN cPanel-generated handler.*?# php -- END cPanel-generated handler[^\n]*\n?`)

// importSite unpacks the files of one website and gives its settings the new
// database names. It returns the databases the website uses, and the files
// that still name an old one.
func importSite(ctx context.Context, in spec.Import) (any, error) {
	if in.Site == nil {
		return nil, errors.New("invalid website")
	}
	s := *in.Site
	uid, gid, err := lookup(s.Username)
	if err != nil {
		return nil, err
	}
	pack, err := os.Open(fmt.Sprintf("%s/site-%d.tar", importWork(in.ID), in.N))
	if err != nil {
		return nil, errors.New("this website is not in the backup")
	}
	defer pack.Close()
	tmp := filepath.Join(dataRoot, s.Username, fmt.Sprintf(".restore-%d", s.ID))
	if err := os.RemoveAll(tmp); err != nil {
		return nil, err
	}
	if err := os.Mkdir(tmp, 0o700); err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	for _, d := range []string{"/new", "/new/public", "/new/.home"} {
		if err := os.Mkdir(tmp+d, 0o750); err != nil {
			return nil, err
		}
		if err := os.Lchown(tmp+d, uid, gid); err != nil {
			return nil, err
		}
	}
	if err := needImage(ctx, siteImage(s)); err != nil {
		return nil, err
	}
	args := []string{"run", "-i", "--rm", "--network=none", "--read-only", "--tmpfs=/tmp:mode=1777", "--cap-drop=all", "--security-opt=no-new-privileges", "--log-driver=none",
		"--user", fmt.Sprintf("%d:%d", uid, gid), "-v", tmp + "/new/public:/to", "--entrypoint=tar"}
	if os.Getenv("PANEL_TEST_NO_LIMITS") == "1" {
		args = append(args, "--pids-limit=0")
	}
	c := exec.CommandContext(ctx, "podman", append(args, siteImage(s), "-x", "--no-same-owner", "-C", "/to")...)
	c.Stdin = pack
	if out, err := c.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("the files could not be unpacked: %w: %.400s", err, out)
	}
	root, err := os.OpenRoot(tmp + "/new")
	if err != nil {
		return nil, err
	}
	defer root.Close()
	if t := settings(root, "public/.htaccess"); reHandler.MatchString(t) { // it names cPanel's own PHP
		if err := root.WriteFile("public/.htaccess", []byte(reHandler.ReplaceAllString(t, "")), 0o640); err != nil {
			return nil, err
		}
	}
	cp := spec.Copy{From: s, To: s}
	old, used := []string{}, []string{}
	for _, n := range in.Names {
		cp.Databases = append(cp.Databases, spec.Pair{From: spec.Database{Kind: "mysql", Name: n.Name}, To: n.To})
		old = append(old, n.Name)
	}
	if err := resettle(root, cp); err != nil {
		return nil, err
	}
	for _, f := range strings.Fields(settingsFiles) {
		t := settings(root, f)
		for _, n := range in.Names {
			if t != "" && strings.Contains(t, n.To.Name) && !slices.Contains(used, n.To.Name) {
				used = append(used, n.To.Name)
			}
		}
	}
	left := naming(root, old)
	return map[string][]string{"used": used, "left": left}, swapSite(ctx, s, tmp)
}

// importDone removes the unpacked files, and the upload.
func importDone(_ context.Context, in spec.Import) (any, error) {
	if strings.HasPrefix(in.File, "upload-") {
		os.Remove(filepath.Join(importDir, in.File))
	}
	return nil, os.RemoveAll(importWork(in.ID))
}
