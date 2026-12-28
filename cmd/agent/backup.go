// Copyright (C) 2026 Marwan Shokry
// SPDX-License-Identifier: AGPL-3.0-only. Additional terms: see NOTICE

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"hostpanel/internal/spec"
)

/* Backups are made with restic: encrypted, and only what changed takes space.
   Each account has its own snapshots, marked with the account's number, so a
   new account with an old name never sees what was there before. */

const (
	backupDir  = "/var/backups/panel"
	backupRepo = backupDir + "/repo"
	backupWork = backupDir + "/work"
	backupKey  = "/etc/panel/backup.key"
	backupAway = "/etc/panel/backup-away.json"
)

// one use of the repository at a time; a download may run beside it
var backupMu sync.Mutex

func restic(ctx context.Context, env []string, args ...string) *exec.Cmd {
	c := exec.CommandContext(ctx, "nice", append([]string{"-n", "15", "restic", "--retry-lock", "15m", "--password-file", backupKey}, args...)...)
	c.Env = append([]string{"PATH=" + os.Getenv("PATH"), "HOME=/root", "RESTIC_CACHE_DIR=/var/cache/panel-restic", "GOMAXPROCS=2"}, env...)
	for _, k := range []string{"HTTPS_PROXY", "https_proxy", "NO_PROXY", "no_proxy"} {
		if v := os.Getenv(k); v != "" {
			c.Env = append(c.Env, k+"="+v)
		}
	}
	return c
}

func output(c *exec.Cmd) (string, error) {
	var errs strings.Builder
	c.Stderr = &errs
	out, err := c.Output()
	if err != nil {
		msg := strings.TrimSpace(errs.String())
		if len(msg) > 600 {
			msg = msg[len(msg)-600:]
		}
		err = fmt.Errorf("%w: %s", err, msg)
	}
	return string(out), err
}

// repo makes sure the local repository exists.
func repo(ctx context.Context) error {
	for _, d := range []string{backupDir, backupWork} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return err
		}
	}
	if _, err := os.Stat(backupKey); err != nil {
		if _, err := os.Stat(backupRepo + "/config"); err == nil {
			return errors.New("the key of the backups is missing: " + backupKey)
		}
		if err := writeFile(backupKey, randHex()+randHex(), 0o600); err != nil {
			return err
		}
	}
	if _, err := os.Stat(backupRepo + "/config"); err == nil {
		return nil
	}
	_, err := output(restic(ctx, nil, "-r", backupRepo, "init"))
	return err
}

type made struct {
	Snapshot string   `json:"snapshot"`
	Bytes    int64    `json:"bytes"` // the whole backup
	Added    int64    `json:"added"` // what was new in it
	Failed   []string `json:"failed"`
}

// sealed runs restic where nothing exists but the given folders. A customer
// can swap a folder for a link while it is being read; here such a link leads
// nowhere, so a backup can never hold a file of the server or of someone else.
// The key goes in through standard input, because a link could reach a file.
func sealed(ctx context.Context, paths, args []string) (string, error) {
	key, err := os.ReadFile(backupKey)
	if err != nil {
		return "", err
	}
	const cache = "/var/cache/panel-restic"
	if err := os.MkdirAll(cache, 0o700); err != nil {
		return "", err
	}
	const unit = "panel-backup-files.service"
	run(ctx, "", "systemctl", "stop", unit) // left behind when the agent was restarted
	a := []string{"--pipe", "--wait", "--collect", "--quiet", "--unit=" + unit, "-p", "Nice=15", "-p", "RuntimeMaxSec=45min",
		"-p", "TemporaryFileSystem=/ /tmp", "-p", "MountAPIVFS=no", "-p", "PrivateNetwork=yes", "-p", "NoNewPrivileges=yes",
		"-p", "BindReadOnlyPaths=/usr -/bin -/lib -/lib64", "-p", "BindPaths=" + backupRepo + " " + cache,
		"-E", "HOME=/tmp", "-E", "RESTIC_CACHE_DIR=" + cache, "-E", "GOMAXPROCS=2"}
	for _, p := range paths {
		a = append(a, "-p", "BindReadOnlyPaths="+p)
	}
	c := exec.CommandContext(ctx, "systemd-run", append(append(a, "/usr/bin/restic", "--retry-lock", "15m", "-r", backupRepo), args...)...)
	c.Stdin = bytes.NewReader(key)
	c.Cancel = func() error {
		run(context.Background(), "", "systemctl", "stop", unit)
		return c.Process.Kill()
	}
	return output(c)
}

// snapshot saves files and folders under one mark.
func snapshot(ctx context.Context, mark string, paths, exclude []string) (made, error) {
	m := made{Failed: []string{}}
	args := []string{"backup", "--json", "--host", "panel", "--tag", mark}
	for _, x := range exclude {
		args = append(args, "--exclude", x)
	}
	there := []string{}
	for _, p := range paths {
		if _, err := os.Lstat(p); err == nil {
			there = append(there, p)
		}
	}
	out, err := sealed(ctx, there, append(args, there...))
	for _, l := range strings.Split(out, "\n") {
		var s struct {
			Type  string `json:"message_type"`
			ID    string `json:"snapshot_id"`
			Added int64  `json:"data_added"`
			Total int64  `json:"total_bytes_processed"`
		}
		if json.Unmarshal([]byte(l), &s) == nil && s.Type == "summary" {
			m.Snapshot, m.Added, m.Bytes = s.ID, s.Added, s.Total
		}
	}
	if m.Snapshot != "" { // code 3: a file went away while it was read
		var x *exec.ExitError
		if err == nil || errors.As(err, &x) && x.ExitCode() == 3 {
			return m, nil
		}
	}
	if err == nil {
		err = errors.New("the backup program gave no answer")
	}
	return m, err
}

func dump(ctx context.Context, file string, args ...string) error {
	f, err := os.OpenFile(file, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	c := exec.CommandContext(ctx, args[0], args[1:]...)
	var errs strings.Builder
	c.Stdout, c.Stderr = f, &errs
	if err := c.Run(); err != nil {
		os.Remove(file)
		return fmt.Errorf("%w: %.300s", err, strings.TrimSpace(errs.String()))
	}
	return f.Close()
}

func mysqlDump(db string) []string {
	return []string{"mariadb-dump", "--single-transaction", "--quick", "--routines", "--triggers", "--events", "--hex-blob", db}
}

func pgDump(db string) []string {
	return []string{"runuser", "-u", "postgres", "--", "pg_dump", "-h", pgSocket, "-p", "5433", "-Fc", "-Z0", "--no-owner", "--no-privileges", db}
}

func workDir(user string) string { return backupWork + "/" + user }

func backupRun(ctx context.Context, b spec.Backup) (any, error) {
	if _, _, err := lookup(b.Username); err != nil {
		return nil, err
	}
	backupMu.Lock()
	defer backupMu.Unlock()
	if err := repo(ctx); err != nil {
		return nil, err
	}
	work := workDir(b.Username)
	os.RemoveAll(work)
	if err := os.Mkdir(work, 0o700); err != nil {
		return nil, err
	}
	defer os.RemoveAll(work)
	failed, mongo := []string{}, false
	for _, d := range b.Databases {
		var err error
		switch d.Kind {
		case "mysql":
			err = dump(ctx, work+"/mysql-"+d.Name, mysqlDump(d.Name)...)
		case "postgres":
			err = dump(ctx, work+"/postgres-"+d.Name, pgDump(d.Name)...)
		case "mongo": // one server holds them all
			if mongo {
				continue
			}
			mongo = true
			if err = mongoStart(ctx, b.Username); err == nil {
				err = dump(ctx, work+"/mongo.tar", "podman", "exec", "panel-"+b.Username+"-mongo", "sh", "-c", "PGPASSWORD=$POSTGRES_PASSWORD exec pg_basebackup -h 127.0.0.1 -U panel -D - -Ft -X fetch -c fast")
			}
			if b.Suspended {
				mongoStop(ctx, b.Username)
			}
		}
		if err != nil {
			failed = append(failed, fmt.Sprintf("database %s: %v", d.Name, err))
		}
	}
	home := filepath.Join(dataRoot, b.Username)
	paths := []string{work, home}
	for _, d := range b.Domains {
		paths = append(paths, "/var/vmail/"+d)
	}
	m, err := snapshot(ctx, fmt.Sprintf("account:%d", b.ID), paths, []string{home + "/mongo", home + "/.restore-*", home + "/*/.home/.cache"})
	m.Failed = append(m.Failed, failed...)
	return m, err
}

// backupServer saves the panel itself: its database, settings and keys.
func backupServer(ctx context.Context, _ struct{}) (any, error) {
	backupMu.Lock()
	defer backupMu.Unlock()
	if err := repo(ctx); err != nil {
		return nil, err
	}
	work := workDir("-panel")
	os.RemoveAll(work)
	if err := os.Mkdir(work, 0o700); err != nil {
		return nil, err
	}
	defer os.RemoveAll(work)
	if err := dump(ctx, work+"/panel.dump", "runuser", "-u", "postgres", "--", "pg_dump", "-Fc", "-Z0", "panel"); err != nil {
		return nil, err
	}
	return snapshot(ctx, "server", []string{work, "/etc/panel", stateDir, "/etc/letsencrypt", "/var/lib/rspamd/dkim"}, []string{backupKey, backupAway})
}

/* ---- a second copy in another place ---- */

func away() (args, env []string, on bool) {
	b, err := os.ReadFile(backupAway)
	var c spec.Away
	if err != nil || json.Unmarshal(b, &c) != nil || c.Bucket == "" {
		return nil, nil, false
	}
	args, env = place(c)
	return args, env, true
}

func place(c spec.Away) (args, env []string) {
	look := "auto"
	if c.PathStyle {
		look = "path"
	}
	return []string{"-r", "s3:" + c.Endpoint + "/" + c.Bucket + "/" + c.Folder, "-o", "s3.bucket-lookup=" + look},
		[]string{"AWS_ACCESS_KEY_ID=" + c.Key, "AWS_SECRET_ACCESS_KEY=" + c.Secret, "AWS_DEFAULT_REGION=" + c.Region}
}

// backupPlace sets where the second copy goes, and proves that it works
// before it is used. An empty bucket turns it off.
func backupPlace(ctx context.Context, c spec.Away) (any, error) {
	backupMu.Lock()
	defer backupMu.Unlock()
	if err := repo(ctx); err != nil {
		return nil, err
	}
	if c.Bucket == "" {
		err := os.Remove(backupAway)
		if errors.Is(err, os.ErrNotExist) {
			err = nil
		}
		return nil, err
	}
	if c.Secret == "" { // the panel never shows it again, so an empty one means the same
		var o spec.Away
		old, err := os.ReadFile(backupAway)
		if err != nil || json.Unmarshal(old, &o) != nil || o.Key != c.Key {
			return nil, errors.New("enter the secret key")
		}
		c.Secret = o.Secret
	}
	args, env := place(c)
	ctx, cancel := context.WithTimeout(ctx, 40*time.Second) // it tries again and again after an error
	defer cancel()
	_, err := output(restic(ctx, env, append(args, "cat", "config")...))
	var x *exec.ExitError
	if errors.As(err, &x) && x.ExitCode() == 10 { // nothing there yet
		_, err = output(restic(ctx, env, append(args, "init", "--from-repo", backupRepo, "--from-password-file", backupKey, "--copy-chunker-params")...))
	}
	if err != nil {
		if ctx.Err() != nil {
			err = errors.New(strings.TrimPrefix(err.Error(), "signal: killed: "))
		}
		return nil, fmt.Errorf("the storage did not accept it. Check the address, the bucket and the keys. It said: %w", err)
	}
	b, _ := json.Marshal(c)
	return nil, writeFile(backupAway, string(b), 0o600)
}

// backupSync copies everything the other place does not have yet.
func backupSync(ctx context.Context, _ struct{}) (any, error) {
	backupMu.Lock()
	defer backupMu.Unlock()
	args, env, on := away()
	if !on {
		return map[string]bool{"on": false}, nil
	}
	_, err := output(restic(ctx, env, append(args, "copy", "--from-repo", backupRepo, "--from-password-file", backupKey)...))
	return map[string]bool{"on": true}, err
}

func backupInfo(ctx context.Context, _ struct{}) (any, error) {
	var out struct {
		Away  *spec.Away `json:"away"`
		Bytes int64      `json:"bytes"`
		Key   string     `json:"key"`
	}
	if b, err := os.ReadFile(backupAway); err == nil && json.Unmarshal(b, &out.Away) == nil && out.Away != nil {
		out.Away.Secret = ""
	}
	if b, err := os.ReadFile(backupKey); err == nil {
		out.Key = string(b)
	}
	if o, err := exec.CommandContext(ctx, "du", "-sB1", backupRepo).Output(); err == nil {
		fmt.Sscan(string(o), &out.Bytes)
	}
	return out, nil
}

// backupForget deletes backups that are too old, here and in the other place.
func backupForget(ctx context.Context, in spec.Snapshots) (any, error) {
	if len(in.IDs) == 0 {
		return nil, nil
	}
	backupMu.Lock()
	defer backupMu.Unlock()
	// the copy has other numbers, but keeps the first one
	if args, env, on := away(); on {
		out, err := output(restic(ctx, env, append(args, "snapshots", "--json")...))
		if err != nil {
			return nil, err
		}
		var there []struct{ ID, Original string }
		if err := json.Unmarshal([]byte(out), &there); err != nil {
			return nil, err
		}
		gone, old := map[string]bool{}, []string{}
		for _, id := range in.IDs {
			gone[id] = true
		}
		for _, s := range there {
			if gone[s.Original] || gone[s.ID] {
				old = append(old, s.ID)
			}
		}
		if len(old) > 0 {
			if _, err := output(restic(ctx, env, append(append(args, "forget", "--prune"), old...)...)); err != nil {
				return nil, err
			}
		}
	}
	_, err := output(restic(ctx, nil, append([]string{"-r", backupRepo, "forget", "--prune"}, in.IDs...)...))
	return nil, err
}

/* ---- restoring ---- */

// belongs refuses a backup that is not this account's.
func belongs(ctx context.Context, snap string, account int64) error {
	out, err := output(restic(ctx, nil, "-r", backupRepo, "snapshots", "--json", snap))
	if err != nil {
		return err
	}
	var s []struct{ Tags []string }
	if err := json.Unmarshal([]byte(out), &s); err != nil {
		return err
	}
	want := fmt.Sprintf("account:%d", account)
	if len(s) == 1 && len(s[0].Tags) == 1 && s[0].Tags[0] == want {
		return nil
	}
	return errors.New("this backup is not from this account")
}

func fromBackup(snap, path string) source {
	return func(ctx context.Context) *exec.Cmd { return restic(ctx, nil, "-r", backupRepo, "dump", snap, path) }
}

// source makes a program that writes a saved database to its output.
type source func(context.Context) *exec.Cmd

// feed runs a program that reads what a source writes.
func feed(ctx context.Context, from source, change func(io.Reader, io.Writer) error, c *exec.Cmd) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	src := from(ctx)
	var e1, e2 strings.Builder
	out, err := src.StdoutPipe()
	if err != nil {
		return err
	}
	in, err := c.StdinPipe()
	if err != nil {
		return err
	}
	src.Stderr, c.Stderr = &e1, &e2
	if err := c.Start(); err != nil {
		return err
	}
	if err := src.Start(); err != nil {
		in.Close()
		c.Wait()
		return err
	}
	if change == nil {
		change = func(r io.Reader, w io.Writer) error { _, err := io.Copy(w, r); return err }
	}
	cpErr := change(out, in)
	if cpErr != nil {
		cancel()
	}
	srcErr := src.Wait()
	in.Close()
	if err := c.Wait(); err != nil {
		return fmt.Errorf("%w: %.500s", err, strings.TrimSpace(e2.String()))
	}
	if srcErr != nil {
		return fmt.Errorf("reading the data: %w: %.300s", srcErr, strings.TrimSpace(e1.String()))
	}
	return cpErr
}

func backupRestore(ctx context.Context, in spec.Restore) (any, error) {
	uid, gid, err := lookup(in.Username)
	if err != nil {
		return nil, err
	}
	backupMu.Lock()
	defer backupMu.Unlock()
	if err := belongs(ctx, in.Snapshot, in.Account); err != nil {
		return nil, err
	}
	switch in.What {
	case "website":
		return nil, restoreSite(ctx, in, uid, gid)
	case "mailbox":
		n, err := restoreMail(ctx, in)
		return map[string]int{"added": n}, err
	}
	switch in.Database.Kind {
	case "mysql":
		return nil, loadMySQL(ctx, in.Username, in.Database.Name, fromBackup(in.Snapshot, workDir(in.Username)+"/mysql-"+in.Database.Name))
	case "postgres":
		return nil, loadPostgres(ctx, in.Username, in.Database.Name, fromBackup(in.Snapshot, workDir(in.Username)+"/postgres-"+in.Database.Name))
	}
	return nil, restoreMongo(ctx, in, uid, gid)
}

// restoreSite puts the files beside the website first, and then changes
// places, so the website is off for seconds only.
func restoreSite(ctx context.Context, in spec.Restore, uid, gid int) error {
	s := *in.Site
	// a folder of root, so the customer cannot reach it while it fills
	tmp := filepath.Join(dataRoot, s.Username, fmt.Sprintf(".restore-%d", s.ID))
	if err := os.RemoveAll(tmp); err != nil {
		return err
	}
	if err := os.Mkdir(tmp, 0o700); err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	from := filepath.Join(dataRoot, s.Username, strconv.FormatInt(in.SourceID, 10))
	if _, err := output(restic(ctx, nil, "-r", backupRepo, "restore", in.Snapshot+":"+from, "--target", tmp+"/new")); err != nil {
		return err
	}
	if err := os.Lchown(tmp+"/new", uid, gid); err != nil {
		return err
	}
	if err := os.Chmod(tmp+"/new", 0o750); err != nil {
		return err
	}
	return swapSite(ctx, s, tmp)
}

// swapSite puts tmp/new in the place of the website's files.
func swapSite(ctx context.Context, s spec.Site, tmp string) error {
	dir := siteDir(s)
	for _, u := range []string{"-editor", "-web", ""} {
		run(ctx, "", "systemctl", "stop", s.Unit()+u+".service")
	}
	if err := os.Rename(dir, tmp+"/old"); err != nil && !errors.Is(err, os.ErrNotExist) {
		siteApply(ctx, s)
		return err
	}
	if err := os.Rename(tmp+"/new", dir); err != nil {
		os.Rename(tmp+"/old", dir)
		siteApply(ctx, s)
		return err
	}
	_, err := siteApply(ctx, s)
	return err
}

// restoreMail adds the messages of the backup that are not in the mailbox any
// more. Nothing in the mailbox is changed or deleted.
func restoreMail(ctx context.Context, in spec.Restore) (int, error) {
	local, domain, _ := strings.Cut(in.Mailbox, "@")
	box := filepath.Join("/var/vmail", domain, local)
	tmp := workDir("-mail")
	os.RemoveAll(tmp)
	defer os.RemoveAll(tmp)
	if _, err := output(restic(ctx, nil, "-r", backupRepo, "restore", in.Snapshot+":"+box+"/Maildir", "--target", tmp)); err != nil {
		return 0, err
	}
	return addMail(tmp, box)
}

// addMail copies the messages of a Maildir that a mailbox does not have.
func addMail(tmp, box string) (int, error) {
	if _, err := os.Stat(tmp); errors.Is(err, os.ErrNotExist) {
		return 0, nil // an empty mailbox
	}
	have := map[string]bool{}
	base := func(p string) string { b, _, _ := strings.Cut(filepath.Base(p), ":"); return b }
	message := func(p string) bool { d := filepath.Base(filepath.Dir(p)); return d == "cur" || d == "new" }
	filepath.WalkDir(box+"/Maildir", func(p string, d os.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() && message(p) {
			have[base(p)] = true
		}
		return nil
	})
	vm, err := os.Stat("/var/vmail")
	if err != nil {
		return 0, err
	}
	n := 0
	err = filepath.WalkDir(tmp, func(p string, d os.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() || !message(p) || have[base(p)] {
			return err
		}
		rel, _ := filepath.Rel(tmp, p)
		to := filepath.Join(box, "Maildir", rel)
		for _, x := range []string{"cur", "new", "tmp"} {
			if err := mkdirAs(filepath.Join(filepath.Dir(filepath.Dir(to)), x), "/var/vmail", vm); err != nil {
				return err
			}
		}
		if err := copyFile(p, to, vm); err != nil {
			return err
		}
		n++
		return nil
	})
	return n, err
}

// mkdirAs makes a folder, and those above it, with the owner of the mail.
func mkdirAs(dir, stop string, like os.FileInfo) error {
	if _, err := os.Stat(dir); err == nil {
		return nil
	}
	if dir != stop {
		if err := mkdirAs(filepath.Dir(dir), stop, like); err != nil {
			return err
		}
	}
	if err := os.Mkdir(dir, 0o700); err != nil {
		return err
	}
	return ownAs(dir, like)
}

func ownAs(path string, like os.FileInfo) error {
	st := like.Sys().(*syscall.Stat_t)
	return os.Lchown(path, int(st.Uid), int(st.Gid))
}

func copyFile(from, to string, like os.FileInfo) error {
	src, err := os.Open(from)
	if err != nil {
		return err
	}
	defer src.Close()
	dst, err := os.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer dst.Close()
	if _, err := io.Copy(dst, src); err != nil {
		return err
	}
	if st, err := src.Stat(); err == nil { // the date shown for the message
		os.Chtimes(to, st.ModTime(), st.ModTime())
	}
	return ownAs(to, like)
}

var reDefiner = regexp.MustCompile("DEFINER=`(?:[^`]|``)*`@`(?:[^`]|``)*`")

// loadMySQL empties a database and fills it from a saved one. It never lets
// that run with more rights than its owner has:
// it signs in as the database's own login, with a second password that works
// only meanwhile.
func loadMySQL(ctx context.Context, username, db string, from source) error {
	hash, err := sql(ctx, fmt.Sprintf("SELECT json_value(priv,'$.authentication_string') FROM mysql.global_priv WHERE user='%s' AND host='localhost';", db))
	hash = strings.TrimSpace(hash)
	if err != nil {
		return err
	}
	if !regexp.MustCompile(`^\*[0-9A-F]{40}$`).MatchString(hash) {
		return errors.New("the login of this database could not be read")
	}
	pw := randHex()
	if _, err := sql(ctx, fmt.Sprintf("ALTER USER '%[1]s'@'localhost' IDENTIFIED VIA mysql_native_password USING '%[2]s' OR mysql_native_password USING PASSWORD('%[3]s');\nDROP DATABASE IF EXISTS `%[1]s`;\nCREATE DATABASE `%[1]s` CHARACTER SET utf8mb4;\n", db, hash, pw)); err != nil {
		return err
	}
	defer sql(context.WithoutCancel(ctx), fmt.Sprintf("ALTER USER '%s'@'localhost' IDENTIFIED VIA mysql_native_password USING '%s';", db, hash))
	if isFull(username) { // what was saved has to fit again; only new data is refused
		if _, err := sql(ctx, fmt.Sprintf("GRANT ALL ON `%s`.* TO '%s'@'localhost';\n", grantName(db), db)); err != nil {
			return err
		}
		defer sql(context.WithoutCancel(ctx), mysqlGrant(username, db))
	}
	c := exec.CommandContext(ctx, "runuser", "-u", username, "--", "mariadb", "--no-defaults", "--sandbox", "--binary-mode", "--default-character-set=utf8mb4", "--max-allowed-packet=1G", "--init-command=SET SESSION max_statement_time=0", "-u", db, db)
	c.Env = []string{"PATH=" + os.Getenv("PATH"), "MYSQL_PWD=" + pw}
	return feed(ctx, from, noDefiner, c)
}

// noDefiner leaves out who made a view, trigger or routine: only an
// administrator may name someone else. Rows of data are not touched.
// Lines about the replication of the server it came from are left out too.
func noDefiner(r io.Reader, w io.Writer) error {
	gtid := false
	buf := make([]byte, 0, 64<<10)
	chunk := make([]byte, 256<<10)
	start, skip := true, false // at the start of a line; inside a line that is only copied
	flush := func(line []byte, end bool) error {
		if start && !skip && (bytes.HasPrefix(line, []byte("SET @@GLOBAL.GTID_PURGED")) || bytes.HasPrefix(line, []byte("SET @@SESSION.SQL_LOG_BIN"))) {
			gtid = true
		}
		if gtid {
			gtid = !bytes.HasSuffix(bytes.TrimSpace(line), []byte(";"))
			return nil
		}
		if start && !skip {
			if len(line) > 6 && string(line[:6]) == "INSERT" {
				skip = true
			} else {
				line = reDefiner.ReplaceAll(line, nil)
			}
		}
		start = end
		if end {
			skip = false
		}
		_, err := w.Write(line)
		return err
	}
	for {
		n, err := r.Read(chunk)
		b := chunk[:n]
		for len(b) > 0 {
			i := bytes.IndexByte(b, '\n')
			if i < 0 {
				buf = append(buf, b...)
				if len(buf) > 1<<20 { // a long line is data
					if e := flush(buf, false); e != nil {
						return e
					}
					buf = buf[:0]
				}
				break
			}
			buf = append(buf, b[:i+1]...)
			if e := flush(buf, true); e != nil {
				return e
			}
			buf, b = buf[:0], b[i+1:]
		}
		if err == io.EOF {
			if len(buf) > 0 {
				return flush(buf, true)
			}
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// loadPostgres signs in as a helper that is only a member of the
// database's own login, for the same reason.
func loadPostgres(ctx context.Context, username, db string, from source) error {
	tmp, pw := username+"_restore", randHex()
	exts, _ := pg(ctx, db, "SELECT extname FROM pg_extension WHERE extname<>'plpgsql';")
	drop := func() { pg(context.WithoutCancel(ctx), "postgres", "DROP ROLE IF EXISTS "+tmp+";") }
	drop()
	// the list of the backup says which extensions it needs
	list := exec.CommandContext(ctx, "runuser", "-u", username, "--", "pg_restore", "-l")
	var toc strings.Builder
	list.Stdout = &toc
	if err := feed(ctx, from, nil, list); err != nil && toc.Len() == 0 {
		return err
	}
	for _, m := range regexp.MustCompile(`(?m) EXTENSION - (\S+)`).FindAllStringSubmatch(toc.String(), -1) {
		exts += "\n" + m[1]
	}
	if _, err := pg(ctx, "postgres", fmt.Sprintf("DROP DATABASE IF EXISTS %[1]s WITH (FORCE);\nCREATE DATABASE %[1]s OWNER %[1]s TEMPLATE template0 ENCODING 'UTF8';\nREVOKE ALL ON DATABASE %[1]s FROM PUBLIC;\nCREATE ROLE %[2]s LOGIN PASSWORD '%[3]s' IN ROLE %[1]s;\nALTER ROLE %[2]s SET role = %[1]s;\n", db, tmp, pw)); err != nil {
		return err
	}
	defer drop()
	for _, e := range strings.Fields(exts) {
		if extensions[e] {
			if _, err := pg(ctx, db, `CREATE EXTENSION IF NOT EXISTS "`+e+`" CASCADE;`); err != nil {
				return err
			}
		}
	}
	c := exec.CommandContext(ctx, "runuser", "-u", username, "--", "pg_restore", "-h", pgSocket, "-p", "5433", "-U", tmp, "-d", db, "--role", db, "--no-owner", "--no-privileges", "--no-comments", "--exit-on-error")
	c.Env = []string{"PATH=" + os.Getenv("PATH"), "PGPASSWORD=" + pw}
	return feed(ctx, from, nil, c)
}

func restoreMongo(ctx context.Context, in spec.Restore, uid, gid int) error {
	if _, err := os.Stat(mongoKey(in.Username)); err != nil {
		return errors.New("make a MongoDB-type database first")
	}
	home := filepath.Join(dataRoot, in.Username)
	tmp := home + "/.restore-mongo"
	os.RemoveAll(tmp)
	if err := os.MkdirAll(tmp+"/new/pg", 0o711); err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	for _, d := range []string{tmp + "/new", tmp + "/new/pg"} {
		if err := os.Chown(d, uid, gid); err != nil {
			return err
		}
		if err := os.Chmod(d, 0o700); err != nil {
			return err
		}
	}
	if err := feed(ctx, fromBackup(in.Snapshot, workDir(in.Username)+"/mongo.tar"), nil, exec.CommandContext(ctx, "runuser", "-u", in.Username, "--", "tar", "-x", "-C", tmp+"/new/pg")); err != nil {
		return err
	}
	mongoStop(ctx, in.Username)
	if err := os.Rename(home+"/mongo", tmp+"/old"); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	err := os.Rename(tmp+"/new", home+"/mongo")
	if err == nil {
		err = mongoStart(ctx, in.Username)
	}
	if err != nil { // back to what was there
		mongoStop(ctx, in.Username)
		os.RemoveAll(home + "/mongo")
		os.Rename(tmp+"/old", home+"/mongo")
		mongoStart(ctx, in.Username)
	}
	return err
}

// backupDownload sends the files of one website as a zip file.
func backupDownload(w http.ResponseWriter, r *http.Request) {
	var in spec.Restore
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || !spec.Snapshot(in.Snapshot) || !spec.Username(in.Username) || in.SourceID <= 0 {
		reply(w, 400, map[string]string{"error": "invalid backup"})
		return
	}
	if err := belongs(r.Context(), in.Snapshot, in.Account); err != nil {
		reply(w, 400, map[string]string{"error": err.Error()})
		return
	}
	c := restic(r.Context(), nil, "-r", backupRepo, "dump", "--archive", "zip", in.Snapshot+":"+filepath.Join(dataRoot, in.Username, strconv.FormatInt(in.SourceID, 10)), "/")
	c.Stdout = w
	w.Header().Set("Content-Type", "application/zip")
	if err := c.Run(); err != nil {
		panic(http.ErrAbortHandler)
	}
}
