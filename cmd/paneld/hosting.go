// Copyright (C) 2026 Marwan Shokry
// SPDX-License-Identifier: AGPL-3.0-only. Additional terms: see NOTICE

package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"golang.org/x/crypto/bcrypt"

	"hostpanel/internal/spec"
)

type site struct {
	ID        int64     `json:"id"`
	UserID    int64     `json:"user_id"`
	Username  string    `json:"username"`
	Domain    string    `json:"domain"`
	Kind      string    `json:"kind"`
	Port      int       `json:"-"`
	HTTPS     bool      `json:"https" db:"https"`
	Off       bool      `json:"off"`
	CreatedAt time.Time `json:"created_at"`

	Version     string        `json:"version"`
	Build       string        `json:"-"`
	PrevVersion string        `json:"prev_version"`
	PrevBuild   string        `json:"-"`
	Release     string        `json:"release" db:"-"`
	PrevRelease string        `json:"prev_release" db:"-"`
	AutoUpdate  bool          `json:"auto_update"`
	PausedBy    string        `json:"paused_by"`
	CustomConf  bool          `json:"custom_conf"`
	Cache       int           `json:"cache"` // 0 off, 1 on
	CacheGen    int           `json:"-"`
	DownSince   *time.Time    `json:"down_since"`
	Fails       int           `json:"-"`
	DiskFull    bool          `json:"-"`
	FailedBuild string        `json:"-"` // it did not work with this release
	StagingOf   *int64        `json:"staging_of"`
	Redis       bool          `json:"redis"`
	Workers     []spec.Worker `json:"-"`
	SSHHash     string        `json:"-" db:"ssh_hash"`
}

const siteQ = `select s.*,u.username,u.disk_full,is_off(u.id) or s.paused_by<>'' as off,
 (select coalesce(json_agg(json_build_object('id',w.id,'command',w.command) order by w.id),'[]') from workers w where w.site_id=s.id and w.enabled) as workers from sites s join users u on u.id=s.user_id `

func (s site) spec() spec.Site {
	return spec.Site{Username: s.Username, ID: s.ID, Domain: s.Domain, Kind: s.Kind, Port: s.Port, EditorPort: s.Port + 10000, Suspended: s.Off,
		Build: s.Build, Custom: s.CustomConf, Cache: s.Cache * s.CacheGen, Redis: s.Redis, Workers: s.Workers, Staging: s.StagingOf != nil, ReadOnly: s.DiskFull && !quotaOn()}
}

// siteLock makes sure one website is changed by one request at a time.
func (a *app) siteLock(id int64) func() {
	l, _ := a.siteLocks.LoadOrStore(id, &sync.Mutex{})
	l.(*sync.Mutex).Lock()
	return l.(*sync.Mutex).Unlock
}

// applySite makes the server match what the panel knows about a website.
func (a *app) applySite(ctx context.Context, id int64) error {
	defer a.siteLock(id)()
	s, err := row[site](ctx, a.db, siteQ+"where s.id=$1", id)
	if err != nil {
		return err
	}
	return a.call(ctx, "site.apply", s.spec(), nil)
}

func (a *app) applySites(ctx context.Context, userID int64) error {
	ss, err := rows[struct{ ID int64 }](ctx, a.db, `select id from sites where user_id=$1 or user_id in (select below($1)) order by id`, userID)
	var first error
	for _, s := range ss {
		if err := a.applySite(ctx, s.ID); err != nil && first == nil {
			first = err // keep going: one broken site must not keep the others online
		}
	}
	if err != nil {
		return err
	}
	return first
}

func (a *app) site(r *req, active bool) (site, error) {
	s, err := row[site](r.Context(), a.db, siteQ+"where s.id=$1", r.id("site"))
	if err != nil {
		return s, errDenied
	}
	r.detail = s.Domain
	if active {
		_, err = a.hosting(r, s.UserID)
	} else {
		_, err = a.open(r, s.UserID)
	}
	return s, err
}

// room checks a plan limit. Callers hold a.change.
func (a *app) room(ctx context.Context, u user, what, col, count string) error {
	var used, limit int
	if err := a.db.QueryRow(ctx, `select (`+count+`)::int, `+col+` from plans where id=$2`, u.ID, *u.PlanID).Scan(&used, &limit); err != nil {
		return err
	}
	if used >= limit {
		return bad("the plan allows %d %s; upgrade the plan to add more", limit, what)
	}
	return nil
}

// free refuses a domain, or a name inside one, that another account uses.
func (a *app) free(ctx context.Context, domain string, userID int64) error {
	if domain == a.cfg.Host {
		return bad("this name belongs to the panel")
	}
	var taken bool
	err := a.db.QueryRow(ctx, `select exists(select 1 from (select domain,user_id from sites union all select domain,user_id from mail_domains union all select domain,user_id from zones) d
	 where d.user_id<>$2 and (d.domain=$1 or right($1,length(d.domain)+1)='.'||d.domain or right(d.domain,length($1)+1)='.'||$1))`, domain, userID).Scan(&taken)
	if err == nil && taken {
		err = bad("this domain is already used by another account")
	}
	return err
}

func cleanDomain(s string) (string, error) {
	d := strings.TrimPrefix(strings.TrimSuffix(strings.ToLower(strings.TrimSpace(s)), "."), "www.")
	if !spec.Domain(d) {
		return "", bad("enter a domain such as example.com")
	}
	return d, nil
}

func (a *app) createSite(r *req) (any, error) {
	u, err := a.hosting(r, r.id("id"))
	if err != nil {
		return nil, err
	}
	var in struct{ Domain, Kind, Title, Version string }
	if err := r.body(&in); err != nil {
		return nil, err
	}
	d, err := cleanDomain(in.Domain)
	if err != nil {
		return nil, err
	}
	r.detail = d
	if !spec.Kinds[in.Kind] {
		return nil, bad("choose a website type")
	}
	if in.Kind == "n8n" && !r.me.wholeServer() && a.setting(r.Context(), "n8n_for_clients") != "1" {
		return nil, bad("n8n is not available for customers on this server")
	}
	if u.DiskFull {
		return nil, bad("the storage of the package is full")
	}
	ctx := context.WithoutCancel(r.Context())
	var rt runtime
	if a.lang(in.Kind) != "" { // downloaded before the lock, because it can take minutes
		if rt, err = a.pick(ctx, in.Kind, in.Version); err != nil {
			return nil, err
		}
	}
	a.change.Lock()
	defer a.change.Unlock()
	if err := a.free(ctx, d, u.ID); err != nil {
		return nil, err
	}
	if err := a.room(ctx, u, "websites", "max_sites", "select count(*) from sites where user_id=$1"); err != nil {
		return nil, err
	}
	if in.Kind == "wordpress" || in.Kind == "laravel" {
		if err := a.room(ctx, u, "databases", "max_databases", "select count(*) from databases where user_id=$1"); err != nil {
			return nil, err
		}
	}
	var id int64
	if err := a.db.QueryRow(ctx, `insert into sites(user_id,domain,kind,port,version,build) select $1,$2,$3,p,$4,$5 from generate_series(20000,29999) p where p not in (select port from sites) limit 1 returning id`, u.ID, d, in.Kind, rt.Version, rt.Build).Scan(&id); err != nil {
		return nil, err
	}
	s, err := row[site](ctx, a.db, siteQ+"where s.id=$1", id)
	if err != nil {
		return nil, err
	}
	out := map[string]any{"id": id}
	err = a.call(ctx, "site.apply", s.spec(), nil)
	if err == nil && in.Kind == "wordpress" {
		wp := spec.WordPress{Site: s.spec(), DBName: fmt.Sprintf("%s_wp%d", u.Username, id), DBPassword: randSecret(32), Title: strings.TrimSpace(in.Title), AdminUser: u.Username, AdminPass: randSecret(20), AdminEmail: u.Email}
		if wp.Title == "" {
			wp.Title = d
		}
		if err = a.addDatabase(ctx, u, "mysql", wp.DBName, wp.DBPassword, id); err == nil {
			err = a.call(ctx, "site.wordpress", wp, nil)
		}
		out["wordpress"] = map[string]string{"url": "http://" + d + a.cfg.webPort() + "/wp-admin/", "username": wp.AdminUser, "password": wp.AdminPass}
		if err != nil {
			a.removeDatabase(ctx, u.Username, database{Name: wp.DBName, Kind: "mysql"})
		}
	}
	if err == nil && in.Kind == "laravel" {
		l := spec.Laravel{Site: s.spec(), DBName: fmt.Sprintf("%s_app%d", u.Username, id), DBPassword: randSecret(32)}
		if err = a.addDatabase(ctx, u, "mysql", l.DBName, l.DBPassword, id); err == nil {
			err = a.call(ctx, "site.laravel", l, nil)
		}
		if err != nil {
			a.removeDatabase(ctx, u.Username, database{Name: l.DBName, Kind: "mysql"})
		}
	}
	if err != nil { // leave nothing half made
		if e := a.removeSite(ctx, s); e != nil {
			return nil, fmt.Errorf("%w (and cleaning up failed: %v)", err, e)
		}
		return nil, err
	}
	if err := a.ensureZone(ctx, u.ID, d); err != nil {
		out["warning"] = "the website works, but its DNS zone was not made: " + err.Error()
	}
	return out, nil
}

// reapply writes every website's settings again, after an update of the panel
// or after the owner changed the server from Nginx to Apache or back. Each web
// server needs its own PHP, so that is fetched first.
func (a *app) reapply(ctx context.Context) error {
	if err := a.applyAccounts(ctx); err != nil {
		fmt.Printf("the limits of the packages: %v\n", err)
	}
	rs, err := rows[runtime](ctx, a.db, `select * from runtimes where enabled`)
	if err != nil {
		return err
	}
	for _, rt := range rs {
		build, err := a.fetch(ctx, rt)
		if err != nil {
			return err
		}
		if _, err := a.db.Exec(ctx, `update sites set build=$3,prev_build='',prev_version='',failed_build='',version=$1 where lang_of(kind)=$2 and (version=$1 or version='' and $4) and build<>$3`, rt.Version, rt.Lang, build, rt.Main); err != nil {
			return err
		}
	}
	var n int
	if err := a.db.QueryRow(ctx, `select count(*) from sites`).Scan(&n); err != nil {
		return err
	}
	ss, err := rows[site](ctx, a.db, siteQ+"order by s.id")
	if err != nil {
		return err
	}
	for _, s := range ss {
		if err := a.applySite(ctx, s.ID); err != nil {
			fmt.Printf("%s: %v\n", s.Domain, err)
			n--
		}
	}
	fmt.Printf("%d of %d websites are up to date\n", n, len(ss))
	return nil
}

func (a *app) removeSite(ctx context.Context, s site) error {
	if err := a.call(ctx, "site.delete", s.spec(), nil); err != nil {
		return err
	}
	_, err := a.db.Exec(ctx, `delete from sites where id=$1`, s.ID)
	return err
}

func (a *app) deleteSite(r *req) (any, error) {
	s, err := a.site(r, true)
	if err != nil {
		return nil, err
	}
	if r.URL.Query().Get("confirm") != s.Domain {
		return nil, bad("type the domain to confirm")
	}
	ctx := context.WithoutCancel(r.Context())
	defer a.siteLock(s.ID)()
	copies, err := rows[database](ctx, a.db, dbQ+`where site_id=$1 and copied`, s.ID)
	if err != nil {
		return nil, err
	}
	if err := a.removeSite(ctx, s); err != nil {
		return nil, err
	}
	for _, d := range copies { // made with the staging copy, and gone with it
		if err := a.removeDatabase(ctx, s.Username, d); err != nil {
			return nil, err
		}
	}
	return nil, nil
}

func (a *app) restartSite(r *req) (any, error) {
	s, err := a.site(r, true)
	if err != nil {
		return nil, err
	}
	return nil, a.call(r.Context(), "site.restart", s.spec(), nil)
}

// powerSite turns a website on or off. Its owner cannot turn on what the
// host turned off.
func (a *app) powerSite(r *req) (any, error) {
	s, err := a.site(r, true)
	if err != nil {
		return nil, err
	}
	var in struct{ On bool }
	if err := r.body(&in); err != nil {
		return nil, err
	}
	host := r.me.wholeServer() || r.me.Role == "reseller"
	by := ""
	if !in.On {
		by = "client"
		if host {
			by = "admin"
		}
	}
	if s.PausedBy == "admin" && !host {
		return nil, bad("your hosting provider turned this website off; please contact them")
	}
	r.detail = s.Domain + map[bool]string{true: " on", false: " off"}[in.On]
	if _, err := a.db.Exec(r.Context(), `update sites set paused_by=$2,fails=0,down_since=null where id=$1`, s.ID, by); err != nil {
		return nil, err
	}
	a.db.Exec(r.Context(), `update alerts set ended_at=now() where key=$1 and ended_at is null`, fmt.Sprintf("site:%d", s.ID))
	return nil, a.applySite(context.WithoutCancel(r.Context()), s.ID)
}

// cacheSite turns the page cache on or off, or empties it.
func (a *app) cacheSite(r *req) (any, error) {
	s, err := a.site(r, true)
	if err != nil {
		return nil, err
	}
	var in struct{ On bool }
	if err := r.body(&in); err != nil {
		return nil, err
	}
	r.detail = fmt.Sprintf("%s: %v", s.Domain, in.On)
	// a new number is a new, empty cache
	if _, err := a.db.Exec(r.Context(), `update sites set cache=$2::boolean::int,cache_gen=extract(epoch from now())::int where id=$1`, s.ID, in.On); err != nil {
		return nil, err
	}
	return nil, a.applySite(context.WithoutCancel(r.Context()), s.ID)
}

func (a *app) siteHTTPS(r *req) (any, error) {
	s, err := a.site(r, true)
	if err != nil {
		return nil, err
	}
	ips, _ := net.DefaultResolver.LookupHost(r.Context(), s.Domain)
	ok := false
	for _, ip := range ips {
		ok = ok || ip == a.cfg.IPv4
	}
	if !ok {
		return nil, bad("%s does not point to this server yet. Set its A record to %s, wait a few minutes and try again.", s.Domain, a.cfg.IPv4)
	}
	u, err := a.open(r, s.UserID)
	if err != nil {
		return nil, err
	}
	if err := a.call(r.Context(), "site.cert", map[string]any{"site": s.spec(), "email": u.Email}, nil); err != nil {
		return nil, err
	}
	_, err = a.db.Exec(r.Context(), `update sites set https=true where id=$1`, s.ID)
	return nil, err
}

func (a *app) siteLogs(r *req) (any, error) {
	s, err := a.site(r, false)
	if err != nil {
		return nil, err
	}
	var out map[string]string
	err = a.call(r.Context(), "site.logs", s.spec(), &out)
	return out, err
}

func (a *app) siteUsage(r *req) (any, error) {
	s, err := a.site(r, false)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	err = a.call(r.Context(), "site.usage", s.spec(), &out)
	return out, err
}

/* ---- terminal ---- */

func (a *app) terminal(w http.ResponseWriter, hr *http.Request) {
	me, sess, err := a.session(hr)
	if err != nil {
		http.Error(w, "please sign in", 401)
		return
	}
	r := &req{Request: hr, w: w, me: me, sess: sess}
	s, err := a.site(r, true)
	if err != nil || !me.may("files", true) {
		http.Error(w, "not found", 404)
		return
	}
	if err := a.canTerminal(hr.Context(), s.UserID); err != nil {
		http.Error(w, err.Error(), 403)
		return
	}
	// Accept refuses a page from another origin, port included
	front, err := websocket.Accept(w, hr, nil)
	if err != nil {
		return
	}
	defer front.CloseNow()
	ctx, cancel := context.WithCancel(hr.Context())
	defer cancel()
	back, _, err := websocket.Dial(ctx, fmt.Sprintf("ws://agent/v1/terminal?username=%s&site=%d", s.Username, s.ID), &websocket.DialOptions{HTTPClient: a.agent})
	if err != nil {
		front.Close(websocket.StatusInternalError, "the terminal could not start")
		return
	}
	defer back.CloseNow()
	a.log(hr, me.Username, s.UserID, "Opened terminal", s.Domain, nil)
	a.join(ctx, cancel, front, back, func() bool { return a.stillAllowed(ctx, sess, s.ID) })
}

// join connects a browser's terminal to the agent's until one side ends, or
// until the person may not use it any more.
func (a *app) join(ctx context.Context, cancel func(), front, back *websocket.Conn, ok func() bool) {
	front.SetReadLimit(1 << 20)
	back.SetReadLimit(1 << 20)
	pipe := func(dst, src *websocket.Conn) {
		defer cancel()
		for {
			t, b, err := src.Read(ctx)
			if err != nil {
				dst.Close(websocket.StatusNormalClosure, "the terminal was closed")
				return
			}
			if dst.Write(ctx, t, b) != nil {
				return
			}
		}
	}
	go pipe(front, back)
	go pipe(back, front)
	// deactivating the account or signing out also ends an open terminal
	t := time.NewTicker(10 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if !ok() {
				return
			}
		}
	}
}

func (a *app) stillAllowed(ctx context.Context, sess []byte, siteID int64) bool {
	s, err := row[site](ctx, a.db, siteQ+"where s.id=$1", siteID)
	return err == nil && !s.Off && a.mayStill(ctx, sess, s.UserID, "files")
}

// mayStill checks again that a signed-in person can work in an account.
func (a *app) mayStill(ctx context.Context, sess []byte, userID int64, menu string) bool {
	u, err := a.sessionUser(ctx, sess)
	if err != nil || !u.may(menu, true) {
		return false
	}
	id, as := u.see()
	var ok bool
	err = a.db.QueryRow(ctx, `select not is_off($3) and ($2='admin' or $3=$1 or $3 in (select below($1)))`, id, as, userID).Scan(&ok)
	return err == nil && ok
}

/* ---- VS Code ----
   The editor shows files a customer controls, so it lives on another port:
   to the browser that is another origin, and it cannot act in the panel. */

type editSession struct {
	site    site
	sess    []byte
	file    string
	checked time.Time
	expires time.Time
}

type editors struct {
	mu sync.Mutex
	m  map[string]*editSession // hash of ticket or cookie
}

func key(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }

func (e *editors) put(tok string, s *editSession) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.m == nil {
		e.m = map[string]*editSession{}
	}
	for k, v := range e.m {
		if time.Now().After(v.expires) {
			delete(e.m, k)
		}
	}
	e.m[key(tok)] = s
}

func (e *editors) get(tok string, take bool) (editSession, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	s, ok := e.m[key(tok)]
	if !ok || time.Now().After(s.expires) {
		return editSession{}, false
	}
	if take {
		delete(e.m, key(tok))
	}
	return *s, true
}

func (a *app) openEditor(r *req) (any, error) {
	s, err := a.site(r, true)
	if err != nil {
		return nil, err
	}
	if err := a.call(r.Context(), "editor.start", s.spec(), nil); err != nil {
		return nil, err
	}
	return map[string]string{"url": a.editorTicket(s, r.sess, "")}, nil
}

// editorTicket is an address that opens VS Code once, at a file if one is given.
func (a *app) editorTicket(s site, sess []byte, file string) string {
	t := randToken(32)
	a.editors.put("ticket:"+t, &editSession{site: s, sess: sess, file: file, expires: time.Now().Add(time.Minute)})
	return "https://" + a.cfg.Host + ":8444/panel-open?t=" + t
}

const editorCookie = "__Host-editor"

func (a *app) editorProxy() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/panel-open" {
			s, ok := a.editors.get("ticket:"+r.URL.Query().Get("t"), true)
			if !ok {
				http.Error(w, "This link has expired. Open VS Code again from the panel.", 403)
				return
			}
			tok := randToken(32)
			s.expires = time.Now().Add(12 * time.Hour)
			a.editors.put(tok, &s)
			http.SetCookie(w, &http.Cookie{Name: editorCookie, Value: tok, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode})
			at := "/?folder=/site"
			if s.file != "" {
				at += "&payload=" + url.QueryEscape(`[["openFile","vscode-remote:///site/`+s.file+`"]]`)
			}
			http.Redirect(w, r, at, http.StatusSeeOther)
			return
		}
		c, err := r.Cookie(editorCookie)
		var s editSession
		ok := false
		if err == nil {
			s, ok = a.editors.get(c.Value, false)
		}
		if !ok {
			http.Error(w, "Open VS Code from the panel.", 403)
			return
		}
		if time.Since(s.checked) > 15*time.Second {
			if !a.stillAllowed(r.Context(), s.sess, s.site.ID) {
				http.Error(w, "Please sign in to the panel again.", 403)
				return
			}
			s.checked = time.Now()
			a.editors.put(c.Value, &s)
		}
		target := &url.URL{Scheme: "http", Host: fmt.Sprintf("127.0.0.1:%d", s.site.Port+10000)}
		(&httputil.ReverseProxy{Rewrite: func(p *httputil.ProxyRequest) {
			p.SetURL(target)
			p.Out.Host = p.In.Host
			// the customer's container must never see the panel's cookies
			p.Out.Header.Del("Cookie")
			for _, c := range p.In.Cookies() {
				if !strings.HasPrefix(c.Name, "__Host-") && !strings.HasPrefix(c.Name, "roundcube") {
					p.Out.AddCookie(c)
				}
			}
		}, ErrorHandler: func(w http.ResponseWriter, _ *http.Request, _ error) {
			http.Error(w, "VS Code has stopped. Open it again from the panel.", 502)
		}}).ServeHTTP(w, r)
	})
}

/* ---- databases ---- */

type database struct {
	ID        int64     `json:"id"`
	UserID    int64     `json:"-"`
	Name      string    `json:"name"`
	Kind      string    `json:"kind"`
	SiteID    *int64    `json:"site_id"`
	Copied    bool      `json:"copied"`
	CopyOf    *int64    `json:"-"`
	CreatedAt time.Time `json:"created_at"`
}

const dbQ = `select * from databases `

func (a *app) addDatabase(ctx context.Context, u user, kind, name, pw string, siteID int64) error {
	if _, err := a.db.Exec(ctx, `insert into databases(user_id,name,kind,site_id) values($1,$2,$3,(select id from sites where id=$4 and user_id=$1))`, u.ID, name, kind, siteID); err != nil {
		return err
	}
	if err := a.call(ctx, "db.create", spec.Database{Username: u.Username, Kind: kind, Name: name, Password: pw}, nil); err != nil {
		a.db.Exec(ctx, `delete from databases where name=$1`, name)
		return err
	}
	return nil
}

func (a *app) createDatabase(r *req) (any, error) {
	u, err := a.hosting(r, r.id("id"))
	if err != nil {
		return nil, err
	}
	var in struct {
		Name, Kind string
		SiteID     int64 `json:"site_id"`
	}
	if err := r.body(&in); err != nil {
		return nil, err
	}
	if in.Kind == "" {
		in.Kind = "mysql"
	}
	name := u.Username + "_" + strings.ToLower(strings.TrimSpace(in.Name))
	r.detail = name
	if !spec.DBName(name) || name == u.Username+"_panel" || !spec.DBKinds[in.Kind] {
		return nil, bad("use letters and numbers only, and another name than panel")
	}
	if u.DiskFull {
		return nil, bad("the storage of the package is full")
	}
	a.change.Lock()
	defer a.change.Unlock()
	if err := a.room(r.Context(), u, "databases", "max_databases", "select count(*) from databases where user_id=$1"); err != nil {
		return nil, err
	}
	pw := randSecret(24)
	return connection(database{Name: name, Kind: in.Kind}, pw), a.addDatabase(context.WithoutCancel(r.Context()), u, in.Kind, name, pw, in.SiteID)
}

func (a *app) removeDatabase(ctx context.Context, username string, d database) error {
	if err := a.call(ctx, "db.delete", spec.Database{Username: username, Kind: d.Kind, Name: d.Name}, nil); err != nil {
		return err
	}
	_, err := a.db.Exec(ctx, `delete from databases where name=$1`, d.Name)
	return err
}

func (a *app) deleteDatabase(r *req) (any, error) {
	d, err := row[database](r.Context(), a.db, `select * from databases where id=$1`, r.id("db"))
	if err != nil {
		return nil, errDenied
	}
	r.detail = d.Name
	u, err := a.hosting(r, d.UserID)
	if err != nil {
		return nil, err
	}
	if r.URL.Query().Get("confirm") != d.Name {
		return nil, bad("type the database name to confirm")
	}
	return nil, a.removeDatabase(context.WithoutCancel(r.Context()), u.Username, d)
}

/* ---- email ---- */

type mailDomain struct {
	ID       int64     `json:"id"`
	UserID   int64     `json:"-"`
	Domain   string    `json:"domain"`
	Token    string    `json:"token"`
	Verified bool      `json:"verified"`
	DKIM     string    `json:"dkim" db:"dkim"`
	Boxes    []mailbox `json:"mailboxes" db:"-"`
}

type mailbox struct {
	ID       int64  `json:"id"`
	DomainID int64  `json:"-"`
	Local    string `json:"local"`
	Blocked  bool   `json:"blocked"`
	QuotaMB  int    `json:"quota_mb" db:"quota_mb"`
}

func (a *app) mailOf(ctx context.Context, userID int64) ([]mailDomain, error) {
	ds, err := rows[mailDomain](ctx, a.db, `select id,user_id,domain,token,verified,dkim from mail_domains where user_id=$1 order by domain`, userID)
	if err != nil {
		return nil, err
	}
	for i := range ds {
		if ds[i].Boxes, err = rows[mailbox](ctx, a.db, `select id,domain_id,local,quota_mb,blocked from mailboxes where domain_id=$1 order by local`, ds[i].ID); err != nil {
			return nil, err
		}
	}
	return ds, nil
}

func (a *app) syncMail(ctx context.Context) error {
	a.mailMu.Lock()
	defer a.mailMu.Unlock()
	ctx = context.WithoutCancel(ctx)
	var m spec.Mail
	ds, err := rows[mailDomain](ctx, a.db, `select id,user_id,domain,token,verified,dkim from mail_domains where verified order by domain`)
	if err != nil {
		return err
	}
	for _, d := range ds {
		m.Domains = append(m.Domains, d.Domain)
	}
	m.Mailboxes, err = rows[spec.Mailbox](ctx, a.db, `select b.local||'@'||d.domain as address,b.hash,b.quota_mb as "quotamb",not is_off(d.user_id) as active
	 from mailboxes b join mail_domains d on d.id=b.domain_id join users u on u.id=d.user_id where d.verified order by 1`)
	if err != nil {
		return err
	}
	return a.call(ctx, "mail.apply", m, nil)
}

func (a *app) mailDomain(r *req, id int64) (mailDomain, user, error) {
	d, err := row[mailDomain](r.Context(), a.db, `select id,user_id,domain,token,verified,dkim from mail_domains where id=$1`, id)
	if err != nil {
		return d, user{}, errDenied
	}
	r.detail = d.Domain
	u, err := a.hosting(r, d.UserID)
	return d, u, err
}

func (a *app) addMailDomain(r *req) (any, error) {
	u, err := a.hosting(r, r.id("id"))
	if err != nil {
		return nil, err
	}
	var in struct{ Domain string }
	if err := r.body(&in); err != nil {
		return nil, err
	}
	d, err := cleanDomain(in.Domain)
	if err != nil {
		return nil, err
	}
	r.detail = d
	a.change.Lock()
	defer a.change.Unlock()
	_, err = a.makeMailDomain(r.Context(), u, d)
	return nil, err
}

// makeMailDomain adds email for a domain. Callers hold a.change.
func (a *app) makeMailDomain(ctx context.Context, u user, d string) (mailDomain, error) {
	none := mailDomain{}
	if err := a.free(ctx, d, u.ID); err != nil {
		return none, err
	}
	if p, err := row[plan](ctx, a.db, "select "+planCols+"where p.id=$1", *u.PlanID); err != nil || p.MaxMailboxes == 0 {
		return none, bad("email is not part of this package")
	}
	var key struct{ TXT string }
	if err := a.call(ctx, "mail.dkim", map[string]string{"domain": d}, &key); err != nil {
		return none, err
	}
	tok := "panel-verify=" + randSecret(24)
	if _, err := a.db.Exec(ctx, `insert into mail_domains(user_id,domain,token,dkim) values($1,$2,$3,$4)`, u.ID, d, tok, key.TXT); err != nil {
		return none, err
	}
	if err := a.ensureZone(ctx, u.ID, d); err != nil {
		return none, err
	}
	if err := a.addMailRecords(ctx, u.ID, d, tok, key.TXT); err != nil {
		return none, err
	}
	return row[mailDomain](ctx, a.db, `select id,user_id,domain,token,verified,dkim from mail_domains where domain=$1`, d)
}

// verifyMailDomain needs proof of ownership. Without it, one customer could add
// a domain they do not own and receive mail that others here send to it.
func (a *app) verifyMailDomain(r *req) (any, error) {
	d, _, err := a.mailDomain(r, r.id("domain"))
	if err != nil {
		return nil, err
	}
	var in struct{ Force bool }
	if err := r.body(&in); err != nil {
		return nil, err
	}
	if in.Force && !r.me.wholeServer() {
		return nil, userErr{403, "only an admin can approve a domain without the check"}
	}
	if !in.Force {
		txt, _ := net.DefaultResolver.LookupTXT(r.Context(), d.Domain)
		ok := false
		for _, t := range txt {
			ok = ok || t == d.Token
		}
		if !ok {
			return nil, bad("the TXT record was not found yet; DNS changes can take up to an hour")
		}
	}
	if _, err := a.db.Exec(r.Context(), `update mail_domains set verified=true where id=$1`, d.ID); err != nil {
		return nil, err
	}
	return nil, a.syncMail(r.Context())
}

func (a *app) deleteMailDomain(r *req) (any, error) {
	d, _, err := a.mailDomain(r, r.id("domain"))
	if err != nil {
		return nil, err
	}
	if r.URL.Query().Get("confirm") != d.Domain {
		return nil, bad("type the domain to confirm")
	}
	if _, err := a.db.Exec(r.Context(), `delete from mail_domains where id=$1`, d.ID); err != nil {
		return nil, err
	}
	if err := a.syncMail(r.Context()); err != nil {
		return nil, err
	}
	return nil, a.forgetMail(r.Context(), d.Domain, "")
}

func (a *app) forgetMail(ctx context.Context, domain, local string) error {
	return a.call(ctx, "mail.forget", map[string]string{"domain": domain, "local": local}, nil)
}

func mailHash(pw string) (string, error) {
	if err := goodPassword(pw); err != nil {
		return "", err
	}
	if len(pw) > 72 {
		return "", bad("the password can have at most 72 characters")
	}
	h, err := bcrypt.GenerateFromPassword([]byte(pw), 11)
	return string(h), err
}

func (a *app) createMailbox(r *req) (any, error) {
	d, u, err := a.mailDomain(r, r.id("domain"))
	if err != nil {
		return nil, err
	}
	var in struct {
		Local, Password string
		QuotaMB         int `json:"quota_mb"`
	}
	if err := r.body(&in); err != nil {
		return nil, err
	}
	in.Local = strings.ToLower(strings.TrimSpace(in.Local))
	r.detail = in.Local + "@" + d.Domain
	if !spec.Local(in.Local) || in.QuotaMB < 10 || in.QuotaMB > 102400 {
		return nil, bad("check the mailbox name and size")
	}
	h, err := mailHash(in.Password)
	if err != nil {
		return nil, err
	}
	a.change.Lock()
	defer a.change.Unlock()
	if err := a.room(r.Context(), u, "mailboxes", "max_mailboxes", "select count(*) from mailboxes b join mail_domains d on d.id=b.domain_id where d.user_id=$1"); err != nil {
		return nil, err
	}
	var limit, given int
	if err := a.db.QueryRow(r.Context(), `select p.mail_mb,(select coalesce(sum(b.quota_mb),0) from mailboxes b join mail_domains d on d.id=b.domain_id where d.user_id=$1)::int from plans p where p.id=$2`, u.ID, *u.PlanID).Scan(&limit, &given); err != nil {
		return nil, err
	}
	if limit > 0 && given+in.QuotaMB > limit {
		return nil, bad("the package has %d MB for email and %d MB is given to other mailboxes; choose at most %d MB", limit, given, max(0, limit-given))
	}
	if _, err := a.db.Exec(r.Context(), `insert into mailboxes(domain_id,local,hash,quota_mb) values($1,$2,$3,$4)`, d.ID, in.Local, h, in.QuotaMB); err != nil {
		return nil, err
	}
	// a new mailbox starts empty, whoever had this address before
	if err := a.forgetMail(r.Context(), d.Domain, in.Local); err != nil {
		return nil, err
	}
	return nil, a.syncMail(r.Context())
}

func (a *app) mailbox(r *req) (mailbox, error) {
	b, err := row[mailbox](r.Context(), a.db, `select id,domain_id,local,quota_mb,blocked from mailboxes where id=$1`, r.id("box"))
	if err != nil {
		return b, errDenied
	}
	d, _, err := a.mailDomain(r, b.DomainID)
	r.detail = b.Local + "@" + d.Domain
	return b, err
}

func (a *app) mailboxPassword(r *req) (any, error) {
	b, err := a.mailbox(r)
	if err != nil {
		return nil, err
	}
	var in struct{ Password string }
	if err := r.body(&in); err != nil {
		return nil, err
	}
	h, err := mailHash(in.Password)
	if err != nil {
		return nil, err
	}
	if _, err := a.db.Exec(r.Context(), `update mailboxes set hash=$1 where id=$2`, h, b.ID); err != nil {
		return nil, err
	}
	return nil, a.syncMail(r.Context())
}

func (a *app) deleteMailbox(r *req) (any, error) {
	b, err := a.mailbox(r)
	if err != nil {
		return nil, err
	}
	if _, err := a.db.Exec(r.Context(), `delete from mailboxes where id=$1`, b.ID); err != nil {
		return nil, err
	}
	if err := a.syncMail(r.Context()); err != nil {
		return nil, err
	}
	_, domain, _ := strings.Cut(r.detail, "@")
	return nil, a.forgetMail(r.Context(), domain, b.Local)
}

/* ---- DNS ---- */

type zone struct {
	ID      int64         `json:"id"`
	UserID  int64         `json:"-"`
	Domain  string        `json:"domain"`
	Serial  int64         `json:"-"`
	Records []spec.Record `json:"records" db:"-"`
}

func (a *app) zoneRecords(ctx context.Context, id int64) ([]spec.Record, error) {
	return rows[spec.Record](ctx, a.db, `select id,name,type,value,priority,ttl from records where zone_id=$1 order by name<>'@',name,type,id`, id)
}

func (a *app) zonesOf(ctx context.Context, userID int64) ([]zone, error) {
	zs, err := rows[zone](ctx, a.db, `select id,user_id,domain,serial from zones where user_id=$1 order by domain`, userID)
	if err != nil {
		return nil, err
	}
	for i := range zs {
		if zs[i].Records, err = a.zoneRecords(ctx, zs[i].ID); err != nil {
			return nil, err
		}
	}
	return zs, nil
}

// publish checks the zone and sends it to the DNS server. Callers hold a.change.
func (a *app) publish(ctx context.Context, id int64) error {
	z, err := row[zone](ctx, a.db, `update zones set serial=greatest(serial+1,extract(epoch from now())::bigint) where id=$1 returning id,user_id,domain,serial`, id)
	if err != nil {
		return err
	}
	rs, err := a.zoneRecords(ctx, id)
	if err != nil {
		return err
	}
	return a.call(ctx, "dns.apply", spec.Zone{Domain: z.Domain, Nameservers: a.cfg.Nameservers, Serial: z.Serial, Records: rs}, nil)
}

// ensureZone makes a zone with working defaults, unless the domain or a parent
// of it already has one.
func (a *app) ensureZone(ctx context.Context, userID int64, d string) error {
	var have bool
	if err := a.db.QueryRow(ctx, `select exists(select 1 from zones where domain=$1 or right($1,length(domain)+1)='.'||domain)`, d).Scan(&have); err != nil || have {
		return err
	}
	var id int64
	if err := a.db.QueryRow(ctx, `insert into zones(user_id,domain) values($1,$2) returning id`, userID, d).Scan(&id); err != nil {
		return err
	}
	if _, err := a.db.Exec(ctx, `insert into records(zone_id,name,type,value) values($1,'@','A',$2),($1,'www','CNAME',$3)`, id, a.cfg.IPv4, d+"."); err != nil {
		return err
	}
	return a.publish(ctx, id)
}

func (a *app) addMailRecords(ctx context.Context, userID int64, d, token, dkim string) error {
	var id int64
	if err := a.db.QueryRow(ctx, `select id from zones where domain=$1 and user_id=$2`, d, userID).Scan(&id); err != nil {
		return nil // the domain's DNS is somewhere else; the page shows what to add there
	}
	for _, x := range [][3]string{{"@", "MX", a.cfg.Host + "."}, {"@", "TXT", "v=spf1 mx a:" + a.cfg.Host + " ~all"}, {"@", "TXT", token}, {"dkim._domainkey", "TXT", dkim}, {"_dmarc", "TXT", "v=DMARC1; p=quarantine"}} {
		if _, err := a.db.Exec(ctx, `insert into records(zone_id,name,type,value,priority) select $1,$2,$3,$4,case when $3='MX' then 10 else 0 end
		 where not exists(select 1 from records where zone_id=$1 and name=$2 and type=$3 and (value=$4 or $3='MX'))`, id, x[0], x[1], x[2]); err != nil {
			return err
		}
	}
	return a.publish(ctx, id)
}

func (a *app) zone(r *req) (zone, error) {
	z, err := row[zone](r.Context(), a.db, `select id,user_id,domain,serial from zones where id=$1`, r.id("zone"))
	if err != nil {
		return z, errDenied
	}
	r.detail = z.Domain
	_, err = a.hosting(r, z.UserID)
	return z, err
}

func (a *app) addZone(r *req) (any, error) {
	u, err := a.hosting(r, r.id("id"))
	if err != nil {
		return nil, err
	}
	var in struct{ Domain string }
	if err := r.body(&in); err != nil {
		return nil, err
	}
	d, err := cleanDomain(in.Domain)
	if err != nil {
		return nil, err
	}
	r.detail = d
	a.change.Lock()
	defer a.change.Unlock()
	if err := a.free(r.Context(), d, u.ID); err != nil {
		return nil, err
	}
	return nil, a.ensureZone(r.Context(), u.ID, d)
}

func (a *app) saveRecord(r *req) (any, error) {
	z, err := a.zone(r)
	if err != nil {
		return nil, err
	}
	var in spec.Record
	if err := r.body(&in); err != nil {
		return nil, err
	}
	in.Name = strings.ToLower(strings.TrimSpace(in.Name))
	in.Type = strings.ToUpper(in.Type)
	in.Value = strings.TrimSpace(in.Value)
	if n := strings.TrimSuffix(in.Name, "."); n == z.Domain || n == "" { // full names are fine too
		in.Name = "@"
	} else {
		in.Name = strings.TrimSuffix(n, "."+z.Domain)
	}
	if in.Type == "CNAME" || in.Type == "MX" || in.Type == "NS" || in.Type == "SRV" {
		in.Value = strings.ToLower(in.Value)
	}
	r.detail = fmt.Sprintf("%s: %s %s", z.Domain, in.Type, in.Name)
	if err := in.Validate(); err != nil {
		return nil, bad("%s", err)
	}
	a.change.Lock()
	defer a.change.Unlock()
	rs, err := a.zoneRecords(r.Context(), z.ID)
	if err != nil {
		return nil, err
	}
	next := []spec.Record{in}
	for _, x := range rs {
		if x.ID != in.ID {
			next = append(next, x)
		}
	}
	if err := (spec.Zone{Domain: z.Domain, Nameservers: a.cfg.Nameservers, Serial: 1, Records: next}).Validate(); err != nil {
		return nil, bad("%s", err)
	}
	if in.ID == 0 {
		_, err = a.db.Exec(r.Context(), `insert into records(zone_id,name,type,value,priority,ttl) values($1,$2,$3,$4,$5,$6)`, z.ID, in.Name, in.Type, in.Value, in.Priority, in.TTL)
	} else {
		_, err = a.db.Exec(r.Context(), `update records set name=$1,type=$2,value=$3,priority=$4,ttl=$5 where id=$6 and zone_id=$7`, in.Name, in.Type, in.Value, in.Priority, in.TTL, in.ID, z.ID)
	}
	if err != nil {
		return nil, err
	}
	return nil, a.publish(r.Context(), z.ID)
}

func (a *app) deleteRecord(r *req) (any, error) {
	z, err := a.zone(r)
	if err != nil {
		return nil, err
	}
	a.change.Lock()
	defer a.change.Unlock()
	if _, err := a.db.Exec(r.Context(), `delete from records where id=$1 and zone_id=$2`, r.id("record"), z.ID); err != nil {
		return nil, err
	}
	return nil, a.publish(r.Context(), z.ID)
}

func (a *app) removeZone(ctx context.Context, z zone) error {
	if err := a.call(ctx, "dns.delete", map[string]string{"domain": z.Domain}, nil); err != nil {
		return err
	}
	_, err := a.db.Exec(ctx, `delete from zones where id=$1`, z.ID)
	return err
}

func (a *app) deleteZone(r *req) (any, error) {
	z, err := a.zone(r)
	if err != nil {
		return nil, err
	}
	if r.URL.Query().Get("confirm") != z.Domain {
		return nil, bad("type the domain to confirm")
	}
	return nil, a.removeZone(r.Context(), z)
}
