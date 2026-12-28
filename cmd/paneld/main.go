// Copyright (C) 2026 Marwan Shokry
// SPDX-License-Identifier: AGPL-3.0-only. Additional terms: see NOTICE

// paneld is the panel's web server and API. It runs as the unprivileged
// "panel" user and asks the agent to change the server.
package main

import (
	"bytes"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed schema.sql
var schema string

//go:embed all:dist
var dist embed.FS

type config struct {
	Host        string // public name of this server, e.g. panel.example.com
	IPv4        string
	Nameservers []string
	WebServer   string // nginx or apache
	DSN         string
	AgentSock   string
	Laptop      bool
	WebPort     string // websites are reached on this port, for example when the panel runs inside Docker
}

// version is set when the panel is built.
var version = "dev"

type app struct {
	cfg     config
	db      *pgxpool.Pool
	agent   *http.Client
	change  sync.Mutex // plan limits are checked and used up one request at a time
	mailMu  sync.Mutex
	limiter limiter
	editors editors
	tools   toolBox
	sendMu  sync.Mutex // sending limits are used up one email at a time

	siteLocks   sync.Map
	jobSlots    chan bool
	deploySlots chan bool  // deploys that run at once
	hooks       sync.Map   // websites with a push that is not looked at yet
	backingUp   sync.Mutex // the nightly round
	measuring   sync.Mutex // storage, one round at a time
	storing     sync.Mutex // what the panel and the server know about full storage stays the same
}

// userErr is a message that is safe and useful to show.
type userErr struct {
	code int
	msg  string
}

func (e userErr) Error() string    { return e.msg }
func bad(f string, a ...any) error { return userErr{400, fmt.Sprintf(f, a...)} }

var errDenied = userErr{404, "not found"}

type req struct {
	*http.Request
	w      http.ResponseWriter
	me     user
	sess   []byte
	target int64
	detail string
}

func (r *req) id(name string) int64 {
	n, _ := strconv.ParseInt(r.PathValue(name), 10, 64)
	return n
}

func (r *req) body(v any) error {
	d := json.NewDecoder(http.MaxBytesReader(r.w, r.Body, 1<<20))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return bad("the request was not understood: %v", err)
	}
	return nil
}

func clientIP(r *http.Request) string {
	if ip := r.Header.Get("X-Real-IP"); ip != "" { // set by the web server, the only way in
		return ip
	}
	h, _, _ := net.SplitHostPort(r.RemoteAddr)
	return h
}

func send(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, err error) {
	var ue userErr
	var pg *pgconn.PgError
	switch {
	case errors.As(err, &ue):
		send(w, ue.code, map[string]string{"error": ue.msg})
	case errors.Is(err, pgx.ErrNoRows):
		send(w, 404, map[string]string{"error": "not found"})
	case errors.As(err, &pg) && pg.Code == "23505":
		send(w, 409, map[string]string{"error": "that name is already in use"})
	default:
		log.Printf("error: %v", err)
		send(w, 500, map[string]string{"error": "something went wrong on the server: " + err.Error()})
	}
}

// handle wraps an API call: sign-in, cross-site protection, who may do it and
// the activity log. menu is the part of the panel it belongs to; looking needs
// "view" there and everything else needs "change".
func (a *app) handle(action, menu string, fn func(*req) (any, error), roles ...string) http.HandlerFunc {
	return func(w http.ResponseWriter, hr *http.Request) {
		// browsers do not let another site send this header
		if hr.Method != "GET" && hr.Header.Get("X-Panel") != "1" {
			fail(w, userErr{403, "missing request header"})
			return
		}
		me, sess, err := a.session(hr)
		if err != nil {
			fail(w, userErr{401, "please sign in"})
			return
		}
		r := &req{Request: hr, w: w, me: me, sess: sess}
		var out any
		allowed := len(roles) == 0
		for _, x := range roles {
			allowed = allowed || x == me.Role || x == "admin" && me.Role == "staff" && menu != ""
		}
		allowed = allowed && me.may(menu, hr.Method != "GET")
		if !allowed {
			err = userErr{403, "you do not have access to this"}
		} else {
			out, err = fn(r)
		}
		if hr.Method != "GET" && action != "" {
			a.log(hr, me.Username, r.target, action, r.detail, err)
		}
		if err != nil {
			fail(w, err)
			return
		}
		if out == nil {
			out = map[string]bool{"ok": true}
		}
		send(w, 200, out)
	}
}

func (a *app) log(r *http.Request, actor string, target int64, action, detail string, err error) {
	msg := ""
	if err != nil {
		msg = err.Error()
	}
	var t *int64
	if target > 0 {
		t = &target
	}
	if _, e := a.db.Exec(context.WithoutCancel(r.Context()), `insert into audit(actor,target_id,action,detail,error,ip) values($1,$2,$3,$4,$5,$6)`, actor, t, action, detail, msg, clientIP(r)); e != nil {
		log.Printf("activity log: %v", e)
	}
}

// call asks the agent to do one thing.
func (a *app) call(ctx context.Context, op string, in, out any) error {
	res, err := a.stream(context.WithoutCancel(ctx), op, in)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	data, err := io.ReadAll(res.Body)
	if err != nil {
		return err
	}
	if out != nil {
		return json.Unmarshal(data, out)
	}
	return nil
}

// stream is call for answers too large to hold in memory.
func (a *app) stream(ctx context.Context, op string, in any) (*http.Response, error) {
	b, err := json.Marshal(in)
	if err != nil {
		return nil, err
	}
	rq, err := http.NewRequestWithContext(ctx, "POST", "http://agent/v1/"+op, bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	res, err := a.agent.Do(rq)
	if err != nil {
		return nil, fmt.Errorf("the server agent is not answering: %w", err)
	}
	if res.StatusCode == 200 {
		return res, nil
	}
	defer res.Body.Close()
	var e struct{ Error string }
	json.NewDecoder(res.Body).Decode(&e)
	if res.StatusCode == 400 {
		return nil, bad("%s", e.Error)
	}
	return nil, errors.New(e.Error)
}

func rows[T any](ctx context.Context, db *pgxpool.Pool, q string, args ...any) ([]T, error) {
	rs, err := db.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rs, pgx.RowToStructByNameLax[T])
	if out == nil {
		out = []T{}
	}
	return out, err
}

func row[T any](ctx context.Context, db *pgxpool.Pool, q string, args ...any) (T, error) {
	rs, err := db.Query(ctx, q, args...)
	if err != nil {
		var z T
		return z, err
	}
	return pgx.CollectExactlyOneRow(rs, pgx.RowToStructByNameLax[T])
}

func (c config) webPort() string {
	if c.WebPort == "" {
		return ""
	}
	return ":" + c.WebPort
}

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func (a *app) routes() http.Handler {
	m := http.NewServeMux()
	on := func(p, action, menu string, fn func(*req) (any, error), roles ...string) {
		m.HandleFunc(p, a.handle(action, menu, fn, roles...))
	}
	staff := []string{"admin", "reseller"}
	m.HandleFunc("POST /api/login", a.login)
	on("POST /api/logout", "", "", a.logout)
	on("GET /api/me", "", "", a.getMe)
	on("POST /api/me/password", "Changed own password", "", a.changeMyPassword)
	on("POST /api/me/totp", "Changed two-step sign-in", "", a.setTOTP)
	on("GET /api/notifications", "", "", a.listNotifications)
	on("POST /api/notifications/read", "", "", a.readNotifications)

	on("GET /api/overview", "", "", a.overview)
	on("GET /api/domains", "", "", a.listDomains)
	on("PUT /api/domains/{domain}/renewal", "Set a domain's renewal date", "renewals", a.domainDate, staff...)
	on("GET /api/accounts", "", "", a.listAccounts)
	on("GET /api/accounts/{id}", "", "", a.getAccount)
	on("POST /api/accounts", "Created account", "accounts", a.createAccount, staff...)
	on("PATCH /api/accounts/{id}", "Changed account", "accounts", a.updateAccount, staff...)
	on("POST /api/accounts/{id}/status", "Changed account status", "accounts", a.setStatus, staff...)
	on("POST /api/accounts/{id}/renew", "Renewed account", "renewals", a.renewAccount, staff...)
	on("POST /api/accounts/{id}/password", "Set a new password", "accounts", a.setPassword, "admin", "reseller", "client")
	on("DELETE /api/accounts/{id}", "Deleted account", "accounts", a.deleteAccount, staff...)
	on("GET /api/accounts/{id}/import", "", "accounts", a.showImport, staff...)
	on("PUT /api/accounts/{id}/import", "Read a cPanel backup", "accounts", a.newImport, staff...)
	on("POST /api/accounts/{id}/import", "Brought an account over from cPanel", "accounts", a.startImport, staff...)
	on("GET /api/plans", "", "", a.listPlans, staff...)
	on("POST /api/plans", "Saved package", "plans", a.savePlan, staff...)
	on("POST /api/plans/{plan}/default", "Changed the default package", "plans", a.setDefaultPlan, staff...)
	on("GET /api/disk", "", "plans", a.getDisk, staff...)
	on("POST /api/disk", "Measured the disk speed", "plans", a.measureDisk, "admin")
	on("DELETE /api/plans/{plan}", "Deleted package", "plans", a.deletePlan, staff...)
	on("GET /api/activity", "", "activity", a.activity)
	on("GET /api/addons", "", "", a.listAddons)
	on("POST /api/addons", "Added add-on", "addons", a.addAddon, "admin")
	on("DELETE /api/addons/{addon}", "Removed add-on", "addons", a.deleteAddon, "admin")

	on("GET /api/team", "", "", a.listTeam, "admin")
	on("POST /api/roles", "Saved role", "", a.saveRole, "admin")
	on("DELETE /api/roles/{role}", "Deleted role", "", a.deleteRole, "admin")
	on("POST /api/team", "Added team member", "", a.savePerson, "admin")
	on("PATCH /api/team/{person}", "Changed team member", "", a.savePerson, "admin")
	on("DELETE /api/team/{person}", "Removed team member", "", a.deletePerson, "admin")
	on("GET /api/accounts/{id}/team", "", "", a.listMembers)
	on("POST /api/accounts/{id}/team", "Invited someone", "", a.saveMember)
	on("PATCH /api/accounts/{id}/team/{member}", "Changed someone's access", "", a.saveMember)
	on("DELETE /api/accounts/{id}/team/{member}", "Removed someone's access", "", a.deleteMember)
	on("GET /api/settings", "", "", a.getSettings, "admin")
	on("POST /api/settings", "Changed server settings", "", a.saveSettings, "admin")

	on("GET /api/versions", "", "", a.listVersions)
	on("GET /api/software", "", "updates", a.software, "admin")
	on("POST /api/software", "Added software version", "updates", a.addVersion, "admin")
	on("DELETE /api/software/{version}", "Removed software version", "updates", a.removeVersion, "admin")
	on("POST /api/software/{version}/main", "Changed the standard version", "updates", a.mainVersion, "admin")
	on("POST /api/software/check", "Checked for updates", "updates", a.updateNow, "admin")
	on("POST /api/software/settings", "Changed update settings", "updates", a.updateSettings, "admin")
	on("GET /api/software/server", "", "updates", a.serverUpdateList, "admin")
	on("POST /api/software/server/upgrade", "Updated the server's software", "updates", a.serverUpgrade, "admin")
	on("POST /api/software/server/reboot", "Planned a server restart", "updates", a.serverReboot, "admin")

	on("GET /api/monitoring", "", "monitoring", a.monitoring, staff...)
	m.HandleFunc("GET /api/server/terminal", a.serverTerminal)
	on("GET /api/server/terminal-state", "", "", a.shellState, "admin")

	on("POST /api/accounts/{id}/sites", "Created website", "websites", a.createSite)
	on("DELETE /api/sites/{site}", "Deleted website", "websites", a.deleteSite)
	on("POST /api/sites/{site}/copy", "Made a staging copy", "websites", a.copySite)
	on("POST /api/sites/{site}/live", "Put a staging copy live", "websites", a.putLive)
	on("POST /api/sites/{site}/restart", "Restarted website", "websites", a.restartSite)
	on("POST /api/sites/{site}/power", "Turned website on or off", "websites", a.powerSite)
	on("POST /api/sites/{site}/https", "Turned on HTTPS", "websites", a.siteHTTPS)
	on("POST /api/sites/{site}/version", "Changed software version", "websites", a.siteVersion)
	on("POST /api/sites/{site}/back", "Went back to the version before", "websites", a.siteBack)
	on("POST /api/sites/{site}/auto", "Changed automatic updates", "websites", a.siteAuto)
	on("POST /api/sites/{site}/cache", "Changed the page cache", "websites", a.cacheSite)
	on("GET /api/sites/{site}/logs", "", "websites", a.siteLogs)
	on("GET /api/sites/{site}/usage", "", "", a.siteUsage)
	on("GET /api/sites/{site}/stats", "", "statistics", a.siteStats)
	on("POST /api/sites/{site}/editor", "Opened VS Code", "files", a.openEditor)
	on("POST /api/sites/{site}/conf/open", "Opened web server settings", "files", a.openConf)
	on("POST /api/sites/{site}/conf/save", "Changed web server settings", "files", a.saveConf)
	on("POST /api/sites/{site}/conf/undo", "Undid web server settings", "files", a.undoConf)
	on("POST /api/sites/{site}/redis", "Changed the Redis-type cache", "websites", a.redisSite)
	on("GET /api/accounts/{id}/workers", "", "jobs", a.listWorkers)
	on("POST /api/sites/{site}/workers", "Saved background worker", "jobs", a.saveWorker)
	on("DELETE /api/workers/{worker}", "Deleted background worker", "jobs", a.deleteWorker)
	on("POST /api/workers/{worker}/restart", "Restarted background worker", "jobs", a.restartWorker)
	on("GET /api/workers/{worker}/logs", "", "jobs", a.workerLogs)
	on("GET /api/sites/{site}/git", "", "files", a.showGit)
	on("POST /api/sites/{site}/git", "Connected a Git repository", "files", a.saveGit)
	on("DELETE /api/sites/{site}/git", "Disconnected the Git repository", "files", a.removeGit)
	on("POST /api/sites/{site}/deploy", "Deployed from Git", "files", a.deployNow)
	m.HandleFunc("POST /hooks/git/{token}", a.gitHook)
	on("GET /api/sites/{site}/ssh", "", "files", a.siteSSH)
	on("POST /api/sites/{site}/ssh/keys", "Added SSH key", "files", a.addSSHKey)
	on("DELETE /api/sites/{site}/ssh/keys/{key}", "Removed SSH key", "files", a.deleteSSHKey)
	on("POST /api/sites/{site}/ssh/password", "Changed SSH password", "files", a.sshPassword)
	m.HandleFunc("GET /api/sites/{site}/terminal", a.terminal)

	on("GET /api/accounts/{id}/jobs", "", "jobs", a.listJobs)
	on("POST /api/sites/{site}/jobs", "Saved scheduled job", "jobs", a.saveJob)
	on("POST /api/jobs/{job}/run", "Ran scheduled job", "jobs", a.runJobNow)
	on("DELETE /api/jobs/{job}", "Deleted scheduled job", "jobs", a.deleteJob)

	on("GET /api/accounts/{id}/backups", "", "backups", a.listBackups)
	on("POST /api/accounts/{id}/backups", "Made a backup", "backups", a.makeBackup)
	on("POST /api/backups/{backup}/restore", "Restored from a backup", "backups", a.restoreBackup)
	m.HandleFunc("GET /api/backups/{backup}/download", a.downloadBackup)
	on("GET /api/server/backups", "", "", a.serverBackups, "admin")
	on("POST /api/server/backups", "Changed backup settings", "", a.saveBackups, "admin")
	on("POST /api/server/backups/run", "Started all backups", "", a.backUpNow, "admin")
	on("POST /api/server/backups/place", "Changed where backups are copied", "", a.backupPlace, "admin")
	on("POST /api/server/backups/key", "Looked at the key of the backups", "", a.backupKey, "admin")

	on("POST /api/accounts/{id}/databases", "Created database", "databases", a.createDatabase)
	on("GET /api/databases/{db}", "", "databases", a.databaseInfo)
	on("POST /api/databases/{db}/open", "Opened database tool", "databases", a.openDatabase)
	on("POST /api/databases/{db}/password", "Changed database password", "databases", a.databasePassword)
	on("POST /api/databases/{db}/extension", "Changed database extension", "databases", a.databaseExtension)
	on("POST /api/databases/{db}/site", "Changed the website of a database", "databases", a.databaseSite)
	m.HandleFunc("GET /api/databases/{db}/export", a.databaseExport)
	on("DELETE /api/databases/{db}", "Deleted database", "databases", a.deleteDatabase)

	on("GET /api/email", "", "email", a.allEmail, staff...)
	on("GET /api/email/queue", "", "email", a.emailQueue, "admin")
	on("POST /api/email/queue", "Changed the email queue", "email", a.emailUnqueue, "admin")
	on("GET /api/email/log", "", "email", a.emailLog, "admin")
	on("POST /api/appeals/{appeal}", "Answered appeal", "email", a.answerAppeal, staff...)
	on("POST /api/accounts/{id}/sending", "Changed email sending", "email", a.accountMail, staff...)
	on("POST /api/accounts/{id}/appeal", "Sent appeal", "email", a.sendAppeal)
	on("POST /api/accounts/{id}/mail", "Added email domain", "email", a.addMailDomain)
	on("POST /api/mail/{domain}/verify", "Verified email domain", "email", a.verifyMailDomain)
	on("GET /api/mail/{domain}/log", "", "email", a.accountLog)
	on("DELETE /api/mail/{domain}", "Removed email domain", "email", a.deleteMailDomain)
	on("POST /api/mail/{domain}/mailboxes", "Created mailbox", "email", a.createMailbox)
	on("POST /api/mailboxes/{box}/password", "Changed mailbox password", "email", a.mailboxPassword)
	on("POST /api/mailboxes/{box}/blocked", "Changed mailbox sending", "email", a.blockMailbox, staff...)
	on("DELETE /api/mailboxes/{box}", "Deleted mailbox", "email", a.deleteMailbox)

	on("POST /api/accounts/{id}/zones", "Added DNS zone", "dns", a.addZone)
	on("DELETE /api/zones/{zone}", "Deleted DNS zone", "dns", a.deleteZone)
	on("POST /api/zones/{zone}/records", "Saved DNS record", "dns", a.saveRecord)
	on("DELETE /api/zones/{zone}/records/{record}", "Deleted DNS record", "dns", a.deleteRecord)

	m.HandleFunc("/api/", func(w http.ResponseWriter, _ *http.Request) { fail(w, errDenied) })
	web, _ := fs.Sub(dist, "dist")
	files := http.FileServerFS(web)
	m.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if _, err := fs.Stat(web, strings.TrimPrefix(r.URL.Path, "/")); err != nil || r.URL.Path == "/" {
			r.URL.Path = "/"
			w.Header().Set("Cache-Control", "no-cache")
		}
		files.ServeHTTP(w, r)
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Frame-Options", "DENY")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; font-src 'self' data:; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		m.ServeHTTP(w, r)
	})
}

func main() {
	log.SetFlags(0)
	cfg := config{WebServer: env("PANEL_WEBSERVER", "nginx"), Host: env("PANEL_HOST", "localhost"), IPv4: env("PANEL_IPV4", "127.0.0.1"), Nameservers: strings.Fields(env("PANEL_NAMESERVERS", "ns1.example.com ns2.example.com")),
		DSN: env("PANEL_DSN", "postgres:///panel?host=/run/postgresql"), AgentSock: env("PANEL_AGENT", "/run/panel-agent/agent.sock"), Laptop: env("PANEL_LAPTOP", "") != "", WebPort: env("PANEL_WEB_PORT", "")}
	ctx := context.Background()
	db, err := pgxpool.New(ctx, cfg.DSN)
	if err != nil {
		log.Fatal(err)
	}
	if _, err := db.Exec(ctx, schema); err != nil {
		log.Fatal("database: ", err)
	}
	a := &app{cfg: cfg, db: db, jobSlots: make(chan bool, 20), deploySlots: make(chan bool, 2), agent: &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", cfg.AgentSock)
	}}}}
	if err := a.set(ctx, "web_server", cfg.WebServer); err != nil {
		log.Fatal("database: ", err)
	}
	if len(os.Args) > 1 {
		if err := a.command(ctx, os.Args[1:]); err != nil {
			log.Fatal(err)
		}
		return
	}
	go a.renewals(ctx)
	go a.softwareLoop(ctx)
	go a.monitorLoop(ctx)
	go a.jobLoop(ctx)
	go a.firstPlan(ctx)
	go a.firstSpeed(ctx)
	go a.gitLoop(ctx)
	a.db.Exec(ctx, `update imports set state='failed',error='it was interrupted' where state in ('reading','running')`)
	go a.backupLoop(ctx)
	go a.toolLoop(ctx)
	go a.policyLoop()
	go a.sshLoop()
	go func() { log.Fatal(serve("127.0.0.1:9004", a.toolProxy())) }()
	go func() { log.Fatal(serve("127.0.0.1:9001", a.editorProxy())) }()
	log.Print("panel ready")
	log.Fatal(serve("127.0.0.1:9000", a.routes()))
}

func serve(addr string, h http.Handler) error {
	return (&http.Server{Addr: addr, Handler: h, ReadHeaderTimeout: 10 * time.Second}).ListenAndServe()
}
