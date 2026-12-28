// Copyright (C) 2026 Marwan Shokry
// SPDX-License-Identifier: AGPL-3.0-only. Additional terms: see NOTICE

// The agent is the only part of the panel that runs as root. It listens on a
// Unix socket, accepts only the panel's own user, and only the operations in
// the table below. No operation takes a shell command.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/user"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"hostpanel/internal/spec"
)

const (
	dataRoot   = "/srv/panel"
	stateDir   = "/var/lib/panel-agent"
	quadlets   = "/etc/containers/systemd"
	units      = "/etc/systemd/system"
	webRoot    = "/var/lib/panel-acme"
	imgNginx   = "docker.io/library/nginx:stable-alpine"
	imgEditor  = "docker.io/codercom/code-server:latest"
	imgWebmail = "docker.io/roundcube/roundcubemail:latest-apache"
	imgN8N     = "docker.io/n8nio/n8n:latest"
	imgPMA     = "docker.io/library/phpmyadmin:latest"
	imgAdminer = "docker.io/library/adminer:latest"
	imgDbGate  = "docker.io/dbgate/dbgate:alpine"
	// these two are made for each other, so they move together
	imgCache  = "docker.io/valkey/valkey:9-alpine"
	imgFerret = "docker.io/ferretdb/ferretdb:2"
	imgDocDB  = "docker.io/ferretdb/postgres-documentdb:17"
	pgSocket  = "/var/lib/panel-postgres" // customers' PostgreSQL, apart from the panel's own
)

// changes to the server run one at a time
var mu sync.Mutex

func op[T any](fn func(context.Context, T) (any, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var in T
		d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20))
		d.DisallowUnknownFields()
		if err := d.Decode(&in); err != nil {
			reply(w, 400, map[string]string{"error": "bad request: " + err.Error()})
			return
		}
		if v, ok := any(in).(interface{ Validate() error }); ok {
			if err := v.Validate(); err != nil {
				reply(w, 400, map[string]string{"error": err.Error()})
				return
			}
		}
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 45*time.Minute)
		defer cancel()
		out, err := fn(ctx, in)
		if err != nil {
			log.Printf("%s failed: %v", r.URL.Path, err)
			reply(w, 500, map[string]string{"error": err.Error()})
			return
		}
		if out == nil {
			out = map[string]bool{"ok": true}
		}
		reply(w, 200, out)
	}
}

func locked[T any](fn func(context.Context, T) (any, error)) http.HandlerFunc {
	return op(func(ctx context.Context, in T) (any, error) {
		mu.Lock()
		defer mu.Unlock()
		return fn(ctx, in)
	})
}

func reply(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

// run executes a program directly, never through a shell.
func run(ctx context.Context, stdin, name string, args ...string) (string, error) {
	c := exec.CommandContext(ctx, name, args...)
	if stdin != "" {
		c.Stdin = strings.NewReader(stdin)
	}
	out, err := c.CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if len(msg) > 600 {
			msg = msg[len(msg)-600:]
		}
		return string(out), fmt.Errorf("%s: %v: %s", name, err, msg)
	}
	return string(out), nil
}

func writeFile(path, content string, mode os.FileMode) error {
	tmp := path + ".new"
	if err := os.WriteFile(tmp, []byte(content), mode); err != nil {
		return err
	}
	if err := os.Chmod(tmp, mode); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

type peerListener struct {
	*net.UnixListener
	uid uint32
}

func (l peerListener) Accept() (net.Conn, error) {
	for {
		c, err := l.AcceptUnix()
		if err != nil {
			return nil, err
		}
		raw, err := c.SyscallConn()
		var cred *syscall.Ucred
		if err == nil {
			raw.Control(func(fd uintptr) {
				cred, err = syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
			})
		}
		if err == nil && cred != nil && (cred.Uid == l.uid || cred.Uid == 0) {
			return c, nil
		}
		log.Printf("refused connection from another user")
		c.Close()
	}
}

func main() {
	log.SetFlags(0)
	syscall.Umask(0o022)
	if os.Geteuid() != 0 {
		log.Fatal("the agent must run as root")
	}
	if err := pickWebServer(); err != nil {
		log.Fatal(err)
	}
	pu, err := user.Lookup("panel")
	if err != nil {
		log.Fatal(err)
	}
	uid, _ := strconv.Atoi(pu.Uid)
	gid, _ := strconv.Atoi(pu.Gid)
	for dir, mode := range map[string]os.FileMode{dataRoot: 0o711, stateDir: 0o700, stateDir + "/accounts": 0o700, stateDir + "/mongo": 0o700, stateDir + "/full": 0o700, stateDir + "/custom": 0o755, stateDir + "/tools": 0o711, pgSocket: 0o755, logDir: 0o750, quadlets: 0o755, web.dir: 0o755, webRoot: 0o755, webRoot + "/rev": 0o755} {
		if err := os.MkdirAll(dir, mode); err != nil {
			log.Fatal(err)
		}
		if err := os.Chmod(dir, mode); err != nil { // whatever the umask was
			log.Fatal(err)
		}
	}
	if err := siteConfigs(); err != nil {
		log.Fatal(err)
	}
	os.Chmod(stateDir, 0o711)

	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/account.apply", locked(accountApply))
	mux.HandleFunc("POST /v1/account.delete", locked(accountDelete))
	mux.HandleFunc("POST /v1/account.storage", locked(accountStorage))
	mux.HandleFunc("POST /v1/disk.speed", op(diskSpeed))
	mux.HandleFunc("POST /v1/site.apply", locked(siteApply))
	mux.HandleFunc("POST /v1/site.delete", locked(siteDelete))
	mux.HandleFunc("POST /v1/site.restart", locked(siteRestart))
	mux.HandleFunc("POST /v1/site.logs", op(siteLogs))
	mux.HandleFunc("POST /v1/site.usage", op(siteUsage))
	mux.HandleFunc("POST /v1/site.restarts", op(siteRestarts))
	mux.HandleFunc("POST /v1/site.cert", locked(siteCert))
	mux.HandleFunc("POST /v1/site.wordpress", locked(wordpressInstall))
	mux.HandleFunc("POST /v1/site.laravel", locked(laravelInstall))
	mux.HandleFunc("POST /v1/site.copy", op(siteCopy))
	mux.HandleFunc("POST /v1/side.state", op(sideState))
	mux.HandleFunc("POST /v1/side.restart", op(sideRestart))
	mux.HandleFunc("POST /v1/site.wpcache", op(wpCache))
	mux.HandleFunc("POST /v1/import.put", importPut)
	mux.HandleFunc("POST /v1/import.files", op(importFiles))
	mux.HandleFunc("POST /v1/import.look", op(importLook))
	mux.HandleFunc("POST /v1/import.unpack", op(importUnpack))
	mux.HandleFunc("POST /v1/import.site", op(importSite))
	mux.HandleFunc("POST /v1/import.db", op(importDB))
	mux.HandleFunc("POST /v1/import.mail", op(importMail))
	mux.HandleFunc("POST /v1/import.done", op(importDone))
	mux.HandleFunc("POST /v1/git.key", locked(siteKey))
	mux.HandleFunc("POST /v1/git.check", op(gitCheck))
	mux.HandleFunc("POST /v1/git.deploy", op(gitDeploy))
	mux.HandleFunc("POST /v1/editor.start", op(editorStart))
	mux.HandleFunc("POST /v1/editor.stop", op(editorStop))
	mux.HandleFunc("POST /v1/db.create", locked(dbCreate))
	mux.HandleFunc("POST /v1/db.delete", locked(dbDelete))
	mux.HandleFunc("POST /v1/mail.apply", locked(mailApply))
	mux.HandleFunc("POST /v1/mail.forget", locked(mailForget))
	mux.HandleFunc("POST /v1/mail.dkim", locked(mailDKIM))
	mux.HandleFunc("POST /v1/server.status", op(serverStatus))
	mux.HandleFunc("POST /v1/runtime.fetch", op(runtimeFetch))
	mux.HandleFunc("POST /v1/runtime.exists", op(runtimeExists))
	mux.HandleFunc("POST /v1/runtime.prune", op(runtimePrune))
	mux.HandleFunc("POST /v1/shared.update", op(sharedUpdate))
	mux.HandleFunc("POST /v1/server.updates", op(serverUpdates))
	mux.HandleFunc("POST /v1/server.upgrade", locked(serverUpgrade))
	mux.HandleFunc("POST /v1/server.reboot", locked(serverReboot))
	mux.HandleFunc("POST /v1/db.info", op(dbInfo))
	mux.HandleFunc("POST /v1/db.password", locked(dbPassword))
	mux.HandleFunc("POST /v1/db.extension", locked(dbExtension))
	mux.HandleFunc("POST /v1/db.dump", dbDump)
	mux.HandleFunc("POST /v1/tool.start", op(toolStart))
	mux.HandleFunc("POST /v1/tool.stop", op(toolStop))
	mux.HandleFunc("POST /v1/conf.open", op(confOpen))
	mux.HandleFunc("POST /v1/conf.save", locked(confSave))
	mux.HandleFunc("POST /v1/conf.undo", locked(confUndo))
	mux.HandleFunc("POST /v1/job.run", op(jobRun))
	mux.HandleFunc("POST /v1/usage", op(usageAll))
	mux.HandleFunc("POST /v1/stats.collect", op(statsCollect))
	mux.HandleFunc("POST /v1/mail.queue", op(mailQueue))
	mux.HandleFunc("POST /v1/mail.unqueue", op(mailUnqueue))
	mux.HandleFunc("POST /v1/mail.log", op(mailLog))
	mux.HandleFunc("GET /v1/exec", execSite)
	mux.HandleFunc("GET /v1/shell", serverShell)
	mux.HandleFunc("POST /v1/shell.state", op(shellState))
	mux.HandleFunc("POST /v1/dns.apply", locked(dnsApply))
	mux.HandleFunc("POST /v1/dns.delete", locked(dnsDelete))
	mux.HandleFunc("POST /v1/addons.status", op(addonsStatus))
	mux.HandleFunc("GET /v1/terminal", terminal)
	mux.HandleFunc("POST /v1/backup.run", op(backupRun))
	mux.HandleFunc("POST /v1/backup.server", op(backupServer))
	mux.HandleFunc("POST /v1/backup.place", op(backupPlace))
	mux.HandleFunc("POST /v1/backup.sync", op(backupSync))
	mux.HandleFunc("POST /v1/backup.info", op(backupInfo))
	mux.HandleFunc("POST /v1/backup.forget", op(backupForget))
	mux.HandleFunc("POST /v1/backup.restore", locked(backupRestore))
	mux.HandleFunc("POST /v1/backup.download", backupDownload)

	sock := "/run/panel-agent/agent.sock"
	os.MkdirAll("/run/panel-agent", 0o755)
	os.Remove(sock)
	l, err := net.ListenUnix("unix", &net.UnixAddr{Name: sock, Net: "unix"})
	if err != nil {
		log.Fatal(err)
	}
	os.Chown(sock, 0, gid)
	os.Chmod(sock, 0o660)
	log.Print("agent ready")
	go startLimits()
	log.Fatal(http.Serve(peerListener{l, uint32(uid)}, mux))
}

var errNotManaged = errors.New("this account does not exist on the server")

// lookup returns the Linux ids of an account this agent created, and refuses
// every other system user.
func lookup(username string) (uid, gid int, err error) {
	if !spec.Username(username) {
		return 0, 0, errors.New("invalid username")
	}
	if _, err := os.Stat(stateDir + "/accounts/" + username); err != nil {
		return 0, 0, errNotManaged
	}
	u, err := user.Lookup(username)
	if err != nil {
		return 0, 0, errNotManaged
	}
	uid, _ = strconv.Atoi(u.Uid)
	gid, _ = strconv.Atoi(u.Gid)
	if uid < 1000 {
		return 0, 0, errors.New("refusing to manage a system user")
	}
	return uid, gid, nil
}
