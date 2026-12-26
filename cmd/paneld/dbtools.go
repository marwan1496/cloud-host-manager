// Copyright (C) 2026 Marwan Shokry
// SPDX-License-Identifier: AGPL-3.0-only. Additional terms: see NOTICE

package main

import (
	"context"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"time"

	"hostpanel/internal/spec"
)

var dbKindName = map[string]string{"mysql": "MariaDB", "postgres": "PostgreSQL", "mongo": "MongoDB-type"}
var dbKinds = []string{"mysql", "postgres", "mongo"}

func (a *app) database(r *req, change bool) (database, user, error) {
	d, err := row[database](r.Context(), a.db, `select * from databases where id=$1`, r.id("db"))
	if err != nil {
		return d, user{}, errDenied
	}
	r.detail = d.Name
	if change {
		u, err := a.hosting(r, d.UserID)
		return d, u, err
	}
	u, err := a.open(r, d.UserID)
	return d, u, err
}

func (d database) spec(username string) spec.Database {
	return spec.Database{Username: username, Kind: d.Kind, Name: d.Name}
}

// connection is what a website needs to use a database.
func connection(d database, pw string) map[string]string {
	m := map[string]string{"name": d.Name, "kind": d.Kind, "username": d.Name, "password": pw}
	switch d.Kind {
	case "mysql":
		m["host"], m["socket"] = "localhost", "/run/mysqld/mysqld.sock"
	case "postgres":
		m["host"], m["port"] = "/run/postgresql", "5433"
		m["url"] = fmt.Sprintf("postgresql://%s:%s@/%s?host=/run/postgresql&port=5433", d.Name, pw, d.Name)
	case "mongo":
		m["host"], m["port"] = "mongo", "27017"
		m["url"] = fmt.Sprintf("mongodb://%s:%s@mongo:27017/%s?authSource=admin", d.Name, pw, d.Name)
	}
	return m
}

func (a *app) databaseInfo(r *req) (any, error) {
	d, u, err := a.database(r, false)
	if err != nil {
		return nil, err
	}
	if u.Off {
		return nil, bad("this account is deactivated")
	}
	var info map[string]any
	if err := a.call(r.Context(), "db.info", d.spec(u.Username), &info); err != nil {
		return nil, err
	}
	info["connection"] = connection(d, "PASSWORD")
	return info, nil
}

func (a *app) databasePassword(r *req) (any, error) {
	d, u, err := a.database(r, true)
	if err != nil {
		return nil, err
	}
	s := d.spec(u.Username)
	s.Password = randSecret(24)
	return connection(d, s.Password), a.call(r.Context(), "db.password", s, nil)
}

func (a *app) databaseExtension(r *req) (any, error) {
	d, u, err := a.database(r, true)
	if err != nil {
		return nil, err
	}
	var in struct {
		Extension string
		On        bool
	}
	if err := r.body(&in); err != nil {
		return nil, err
	}
	r.detail = d.Name + ": " + in.Extension
	return nil, a.call(r.Context(), "db.extension", map[string]any{"username": u.Username, "kind": d.Kind, "name": d.Name, "password": "", "extension": in.Extension, "on": in.On}, nil)
}

// databaseSite notes which website uses a database.
func (a *app) databaseSite(r *req) (any, error) {
	d, _, err := a.database(r, true)
	if err != nil {
		return nil, err
	}
	var in struct {
		SiteID int64 `json:"site_id"`
	}
	if err := r.body(&in); err != nil {
		return nil, err
	}
	_, err = a.db.Exec(r.Context(), `update databases set site_id=(select id from sites where id=$2 and user_id=$3) where id=$1`, d.ID, in.SiteID, d.UserID)
	return nil, err
}

// databaseExport streams a compressed copy to the browser.
func (a *app) databaseExport(w http.ResponseWriter, hr *http.Request) {
	me, sess, err := a.session(hr)
	if err != nil {
		http.Error(w, "please sign in", 401)
		return
	}
	r := &req{Request: hr, w: w, me: me, sess: sess}
	if !me.may("databases", true) {
		http.Error(w, "you do not have access to this", 403)
		return
	}
	d, u, err := a.database(r, true)
	if err != nil {
		http.Error(w, "not found", 404)
		return
	}
	res, err := a.stream(hr.Context(), "db.dump", d.spec(u.Username))
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	defer res.Body.Close()
	a.log(hr, me.Username, d.UserID, "Exported database", d.Name, nil)
	w.Header().Set("Content-Type", "application/gzip")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s-%s.sql.gz"`, d.Name, time.Now().Format("2006-01-02")))
	if _, err := io.Copy(w, res.Body); err != nil {
		panic(http.ErrAbortHandler)
	}
}

/* ---- phpMyAdmin, Adminer and DbGate ----
   They live on a port of their own, like VS Code. The panel starts one for
   the customer, already signed in, and stops it an hour after its last use. */

type toolSession struct {
	tool    spec.Tool
	userID  int64
	sess    []byte
	checked time.Time
	used    time.Time
	expires time.Time
}

type toolBox struct {
	mu sync.Mutex
	m  map[string]*toolSession // hash of ticket or cookie
}

func toolPort(userID int64, kind string) int {
	for i, k := range dbKinds {
		if k == kind {
			return 10000 + int((userID*3+int64(i))%10000)
		}
	}
	return 0
}

func (a *app) toolSpec(ctx context.Context, u user, kind string) (spec.Tool, error) {
	ds, err := rows[struct{ Name string }](ctx, a.db, `select name from databases where user_id=$1 and kind=$2 order by name`, u.ID, kind)
	t := spec.Tool{Username: u.Username, Kind: kind, Port: toolPort(u.ID, kind), Base: "https://" + a.cfg.Host + ":8446/" + kind + "/"}
	for _, d := range ds {
		t.Databases = append(t.Databases, d.Name)
	}
	return t, err
}

func (a *app) openDatabase(r *req) (any, error) {
	d, u, err := a.database(r, true)
	if err != nil {
		return nil, err
	}
	t, err := a.toolSpec(r.Context(), u, d.Kind)
	if err != nil {
		return nil, err
	}
	if err := a.call(r.Context(), "tool.start", t, nil); err != nil {
		return nil, err
	}
	tok := randToken(32)
	a.tools.mu.Lock()
	if a.tools.m == nil {
		a.tools.m = map[string]*toolSession{}
	}
	a.tools.m[key("ticket:"+tok)] = &toolSession{tool: t, userID: u.ID, sess: r.sess, used: time.Now(), expires: time.Now().Add(time.Minute)}
	a.tools.mu.Unlock()
	return map[string]string{"url": "https://" + a.cfg.Host + ":8446/open?t=" + tok}, nil
}

func toolCookie(kind string) string { return "__Host-db-" + kind }

func (a *app) toolProxy() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/open" {
			k := key("ticket:" + r.URL.Query().Get("t"))
			a.tools.mu.Lock()
			s, ok := a.tools.m[k]
			delete(a.tools.m, k)
			ok = ok && time.Now().Before(s.expires)
			tok := randToken(32)
			if ok {
				s.expires = time.Now().Add(12 * time.Hour)
				a.tools.m[key(tok)] = s
			}
			a.tools.mu.Unlock()
			if !ok {
				http.Error(w, "This link has expired. Open the database again from the panel.", 403)
				return
			}
			http.SetCookie(w, &http.Cookie{Name: toolCookie(s.tool.Kind), Value: tok, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode})
			http.Redirect(w, r, "/"+s.tool.Kind+"/", http.StatusSeeOther)
			return
		}
		kind, _, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
		c, err := r.Cookie(toolCookie(kind))
		var s toolSession
		ok := false
		if err == nil && spec.DBKinds[kind] {
			a.tools.mu.Lock()
			if p := a.tools.m[key(c.Value)]; p != nil && p.tool.Kind == kind && time.Now().Before(p.expires) {
				p.used = time.Now()
				s, ok = *p, true
			}
			a.tools.mu.Unlock()
		}
		if !ok {
			http.Error(w, "Open the database from the panel.", 403)
			return
		}
		if time.Since(s.checked) > 15*time.Second {
			if !a.mayStill(r.Context(), s.sess, s.userID, "databases") {
				http.Error(w, "Please sign in to the panel again.", 403)
				return
			}
			a.tools.mu.Lock()
			if p := a.tools.m[key(c.Value)]; p != nil {
				p.checked = time.Now()
			}
			a.tools.mu.Unlock()
		}
		target := &url.URL{Scheme: "http", Host: fmt.Sprintf("127.0.0.1:%d", s.tool.Port)}
		(&httputil.ReverseProxy{Rewrite: func(p *httputil.ProxyRequest) {
			p.SetURL(target)
			p.Out.Host = p.In.Host
			p.Out.Header.Set("X-Forwarded-Proto", "https")
			p.Out.Header.Del("Cookie")
			for _, c := range p.In.Cookies() {
				if !strings.HasPrefix(c.Name, "__Host-") && !strings.HasPrefix(c.Name, "roundcube") {
					p.Out.AddCookie(c)
				}
			}
		}, FlushInterval: -1, ErrorHandler: func(w http.ResponseWriter, _ *http.Request, _ error) {
			http.Error(w, "This tool has stopped. Open the database again from the panel.", 502)
		}}).ServeHTTP(w, r)
	})
}

// toolLoop stops tools that nobody used for an hour. After a restart nobody
// is signed in to any, so all of them stop.
func (a *app) toolLoop(ctx context.Context) {
	us, _ := rows[struct {
		ID       int64
		Username string
		Kind     string
	}](ctx, a.db, `select distinct u.id,u.username,d.kind from databases d join users u on u.id=d.user_id`)
	for _, u := range us {
		if err := a.call(ctx, "tool.stop", spec.Tool{Username: u.Username, Kind: u.Kind, Port: toolPort(u.ID, u.Kind)}, nil); err != nil {
			log.Printf("database tool: %v", err)
		}
	}
	for ; ; time.Sleep(5 * time.Minute) {
		stop, live := map[string]spec.Tool{}, map[string]bool{}
		a.tools.mu.Lock()
		for k, s := range a.tools.m {
			id := s.tool.Username + s.tool.Kind
			if time.Since(s.used) > time.Hour || time.Now().After(s.expires) {
				stop[id] = s.tool
				delete(a.tools.m, k)
			} else {
				live[id] = true
			}
		}
		a.tools.mu.Unlock()
		for id, t := range stop {
			if !live[id] {
				a.call(ctx, "tool.stop", t, nil)
			}
		}
	}
}
