// Copyright (C) 2026 Marwan Shokry
// SPDX-License-Identifier: AGPL-3.0-only. Additional terms: see NOTICE

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"hostpanel/internal/spec"
)

/* Software versions. The server offers versions such as PHP 8.4. Each has a
   newest release, its build, such as 8.4.29-1a2b3c4d. A website stays on its
   version and moves to each new release by itself, one website at a time. If
   it stops working, it goes back to the release before. */

type runtime struct {
	ID        int64      `json:"id"`
	Lang      string     `json:"lang"`
	Version   string     `json:"version"`
	Enabled   bool       `json:"enabled"`
	Main      bool       `json:"main"`
	Build     string     `json:"-"`
	Previous  string     `json:"-"`
	Release   string     `json:"release" db:"-"`
	Error     string     `json:"error"`
	CheckedAt *time.Time `json:"checked_at"`
	UpdatedAt *time.Time `json:"updated_at"`
	Sites     int        `json:"sites"`
	Behind    int        `json:"behind"`
	EOL       string     `json:"eol" db:"-"`
}

var langName = map[string]string{"php": "PHP", "node": "Node.js", "python": "Python"}

// eol is when security fixes from the makers end. Later versions get a year
// from the pattern of the ones before.
var eol = map[string]string{
	"php 7.4": "2022-11-28", "php 8.0": "2023-11-26", "php 8.1": "2025-12-31", "php 8.2": "2026-12-31", "php 8.3": "2027-12-31", "php 8.4": "2028-12-31", "php 8.5": "2029-12-31", "php 8.6": "2030-12-31",
	"node 20": "2026-04-30", "node 22": "2027-04-30", "node 24": "2028-04-30", "node 26": "2029-04-30",
	"python 3.10": "2026-10-31", "python 3.11": "2027-10-31", "python 3.12": "2028-10-31", "python 3.13": "2029-10-31", "python 3.14": "2030-10-31", "python 3.15": "2031-10-31",
}

func release(build string) string { r, _, _ := strings.Cut(build, "-"); return r }

func newer(a, b string) bool { // 8.10 is newer than 8.9
	x, y := strings.Split(a, "."), strings.Split(b, ".")
	for i := range min(len(x), len(y)) {
		m, _ := strconv.Atoi(x[i])
		n, _ := strconv.Atoi(y[i])
		if m != n {
			return m > n
		}
	}
	return len(x) > len(y)
}

const runtimeQ = `select r.*,(select count(*) from sites s where s.version=r.version and lang_of(s.kind)=r.lang)::int as sites,
 (select count(*) from sites s where s.version=r.version and lang_of(s.kind)=r.lang and s.build<>r.build)::int as behind from runtimes r `

func (a *app) runtimes(ctx context.Context) ([]runtime, error) {
	rs, err := rows[runtime](ctx, a.db, runtimeQ)
	for i := range rs {
		rs[i].Release, rs[i].EOL = release(rs[i].Build), eol[rs[i].Lang+" "+rs[i].Version]
	}
	sort.Slice(rs, func(i, j int) bool {
		if rs[i].Lang != rs[j].Lang {
			return langOrder[rs[i].Lang] < langOrder[rs[j].Lang]
		}
		return newer(rs[i].Version, rs[j].Version)
	})
	return rs, err
}

var langOrder = map[string]int{"php": 0, "node": 1, "python": 2}

func (a *app) lang(kind string) string { return spec.Lang(kind, a.cfg.WebServer == "apache") }

// pick returns the version a new website gets, and makes sure it is here.
func (a *app) pick(ctx context.Context, kind, version string) (runtime, error) {
	l := a.lang(kind)
	rt, err := row[runtime](ctx, a.db, `select * from runtimes where lang=$1 and enabled and (version=$2 or $2='' and main)`, l, version)
	if err != nil {
		return rt, bad("this server does not offer %s %s", langName[l], version)
	}
	if rt.Build == "" {
		rt.Build, err = a.fetch(ctx, rt)
	}
	return rt, err
}

/* ---- updating ---- */

// fetch downloads the newest release of a version.
func (a *app) fetch(ctx context.Context, rt runtime) (string, error) {
	var out struct{ Build string }
	err := a.call(ctx, "runtime.fetch", spec.Runtime{Lang: rt.Lang, Version: rt.Version}, &out)
	if err != nil {
		a.db.Exec(ctx, `update runtimes set error=$1,checked_at=now() where id=$2`, err.Error(), rt.ID)
		return "", err
	}
	if out.Build != rt.Build {
		_, err = a.db.Exec(ctx, `update runtimes set previous=case when build<>$1 then build else previous end,build=$1,updated_at=now(),checked_at=now(),error='' where id=$2`, out.Build, rt.ID)
		if rt.Build != "" && release(rt.Build) != release(out.Build) {
			a.history(ctx, langName[rt.Lang]+" "+rt.Version, fmt.Sprintf("%s to %s", release(rt.Build), release(out.Build)), true)
		}
	} else {
		_, err = a.db.Exec(ctx, `update runtimes set checked_at=now(),error='' where id=$1`, rt.ID)
	}
	return out.Build, err
}

func (a *app) history(ctx context.Context, what, detail string, ok bool) {
	if _, err := a.db.Exec(ctx, `insert into updates(what,detail,ok) values($1,$2,$3)`, what, detail, ok); err != nil {
		log.Printf("update history: %v", err)
	}
}

// updateSoftware checks every version and moves the websites to new releases.
// Only one run at a time, whether from the panel or the command line.
func (a *app) updateSoftware(ctx context.Context) error {
	conn, err := a.db.Acquire(ctx)
	if err != nil {
		return err
	}
	defer conn.Release()
	var got bool
	if err := conn.QueryRow(ctx, `select pg_try_advisory_lock(7711)`).Scan(&got); err != nil || !got {
		return err
	}
	defer conn.Exec(ctx, `select pg_advisory_unlock(7711)`)
	a.set(ctx, "update_state", "running")
	defer a.set(ctx, "update_state", "")
	rs, err := rows[runtime](ctx, a.db, `select * from runtimes where enabled order by main desc,id`)
	if err != nil {
		return err
	}
	var wg sync.WaitGroup
	slots := make(chan bool, 3)
	for i := range rs {
		wg.Go(func() {
			slots <- true
			defer func() { <-slots }()
			b, err := a.fetch(ctx, rs[i])
			if err != nil {
				log.Printf("%s %s: %v", rs[i].Lang, rs[i].Version, err)
				return
			}
			rs[i].Build = b
		})
	}
	wg.Wait()
	for _, rt := range rs {
		if rt.Build == "" {
			continue
		}
		// websites made by an older panel have no version yet
		if rt.Main {
			if _, err := a.db.Exec(ctx, `update sites set version=$1 where version='' and lang_of(kind)=$2`, rt.Version, rt.Lang); err != nil {
				return err
			}
		}
		ids, err := rows[struct{ ID int64 }](ctx, a.db, `select id from sites where version=$1 and lang_of(kind)=$2 and build<>$3 and failed_build<>$3 and (auto_update or build='') order by id`, rt.Version, rt.Lang, rt.Build)
		if err != nil {
			return err
		}
		for _, s := range ids {
			if err := a.moveSite(ctx, s.ID, rt.Version, rt.Build); err != nil {
				log.Printf("website %d: %v", s.ID, err)
			}
		}
	}
	var shared struct{ Changed []string }
	if err := a.call(ctx, "shared.update", struct{}{}, &shared); err != nil {
		log.Printf("shared software: %v", err)
	}
	for _, c := range shared.Changed {
		a.history(ctx, c, "new release", true)
	}
	a.set(ctx, "update_last", time.Now().Format(time.RFC3339))
	a.offers(ctx, rs)
	a.warnOld(ctx, rs)
	return a.prune(ctx)
}

func (a *app) prune(ctx context.Context) error {
	ks, err := rows[struct{ Lang, Build string }](ctx, a.db, `select lang,build from runtimes union select lang,previous from runtimes
	 union select lang_of(kind),build from sites union select lang_of(kind),prev_build from sites`)
	if err != nil {
		return err
	}
	keep := spec.Keep{}
	for _, k := range ks {
		if k.Lang != "" && k.Build != "" {
			keep[k.Lang] = append(keep[k.Lang], k.Build)
		}
	}
	return a.call(ctx, "runtime.prune", keep, nil)
}

// probe asks a website's own container for its first page.
func probe(ctx context.Context, s site) (int, time.Duration) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	r, _ := http.NewRequestWithContext(ctx, "GET", fmt.Sprintf("http://127.0.0.1:%d/", s.Port), nil)
	r.Host = s.Domain
	r.Header.Set("User-Agent", "HostingPanel-Check/1")
	r.Header.Set("X-Real-IP", "127.0.0.1")
	if s.HTTPS {
		r.Header.Set("X-Forwarded-Proto", "https")
	}
	start := time.Now()
	res, err := http.DefaultTransport.RoundTrip(r)
	if err != nil {
		return 0, time.Since(start)
	}
	res.Body.Close()
	return res.StatusCode, time.Since(start)
}

func works(code int) bool { return code > 0 && code < 500 }

// moveSite puts a website on another release or version, and back again if it
// worked before and does not work after.
func (a *app) moveSite(ctx context.Context, id int64, version, build string) error {
	ctx = context.WithoutCancel(ctx)
	defer a.siteLock(id)()
	s, err := row[site](ctx, a.db, siteQ+"where s.id=$1", id)
	if err != nil {
		return err
	}
	was := s
	before, _ := probe(ctx, s)
	s.Version, s.Build = version, build
	if s.Off { // it starts on the new release when it is turned on again
		_, err := a.db.Exec(ctx, `update sites set version=$2,build=$3 where id=$1`, id, version, build)
		return err
	}
	err = a.call(ctx, "site.apply", s.spec(), nil)
	code := 0
	if err == nil {
		for end := time.Now().Add(75 * time.Second); time.Now().Before(end); time.Sleep(time.Second) {
			if code, _ = probe(ctx, s); works(code) {
				break
			}
			var up struct{ Restarts int }
			if a.call(ctx, "site.restarts", s.spec(), &up); up.Restarts >= 3 { // it crashes again and again
				break
			}
		}
	}
	if err == nil && (works(code) || !works(before)) {
		_, err := a.db.Exec(ctx, `update sites set prev_version=case when version='' then prev_version else version end,prev_build=build,version=$2,build=$3,failed_build='' where id=$1`, id, version, build)
		return err
	}
	why := "it stopped answering"
	switch {
	case err != nil:
		why = err.Error()
	case code >= 500:
		why = fmt.Sprintf("it answered with error %d", code)
	}
	var logs struct{ Logs string }
	a.call(ctx, "site.logs", s.spec(), &logs)
	if t := lastError(logs.Logs); t != "" && err == nil {
		why += ": " + t
	}
	if was.Build != "" {
		if e := a.call(ctx, "site.apply", was.spec(), nil); e != nil {
			why += "; going back failed too: " + e.Error()
		}
	}
	a.db.Exec(ctx, `update sites set failed_build=$2 where id=$1`, id, build)
	a.history(ctx, s.Domain, fmt.Sprintf("went back from %s to %s: %s", release(build), release(was.Build), why), false)
	a.notify(ctx, a.keepers(ctx, s.UserID, "websites"), fmt.Sprintf("move:%d:%s", id, build), "warn", fmt.Sprintf("%s does not work with %s %s and stays on %s. %s", s.Domain, langName[a.lang(s.Kind)], release(build), release(was.Build), why), fmt.Sprintf("/accounts/%d", s.UserID), true)
	return bad("%s does not work with %s %s, so it went back to %s. The reason: %s", s.Domain, langName[a.lang(s.Kind)], release(build), release(was.Build), why)
}

func lastError(logs string) string {
	ls := strings.Split(logs, "\n")
	for i := len(ls) - 1; i >= 0 && i > len(ls)-60; i-- {
		l := strings.ToLower(ls[i])
		if strings.Contains(l, "fatal error") || strings.Contains(l, "error:") || strings.Contains(l, "exception") {
			t := ls[i]
			if _, x, ok := strings.Cut(t, "]: "); ok {
				t = x
			}
			if len(t) > 300 {
				t = t[:300]
			}
			return t
		}
	}
	return ""
}

// offers looks for versions that exist but are not here yet.
func (a *app) offers(ctx context.Context, have []runtime) {
	top := map[string]string{}
	try := map[string]bool{}
	for k := range eol {
		l, v, _ := strings.Cut(k, " ")
		if t, _ := time.Parse("2006-01-02", eol[k]); t.After(time.Now().AddDate(0, 0, -30)) {
			try[k] = true
		}
		if top[l] == "" || newer(v, top[l]) {
			top[l] = v
		}
	}
	for _, r := range have {
		if newer(r.Version, top[r.Lang]) {
			top[r.Lang] = r.Version
		}
	}
	for l, v := range top {
		if l == "node" {
			n, _ := strconv.Atoi(v)
			try[fmt.Sprint(l, " ", n+2)] = true // even numbers get long support
			continue
		}
		major, minor, _ := strings.Cut(v, ".")
		n, _ := strconv.Atoi(minor)
		try[fmt.Sprintf("%s %s.%d", l, major, n+1)] = true
	}
	for _, r := range have {
		delete(try, r.Lang+" "+r.Version)
	}
	for k := range try {
		l, v, _ := strings.Cut(k, " ")
		var out struct{ Exists bool }
		if err := a.call(ctx, "runtime.exists", spec.Runtime{Lang: l, Version: v}, &out); err != nil {
			continue
		}
		if out.Exists {
			t, err := a.db.Exec(ctx, `insert into offers values($1,$2) on conflict do nothing`, l, v)
			if err == nil && t.RowsAffected() == 1 && eol[k] == "" {
				a.notify(ctx, a.keepers(ctx, 0, "updates"), "offer:"+k, "info", langName[l]+" "+v+" is out. You can add it under Updates.", "/updates", false)
			}
		} else {
			a.db.Exec(ctx, `delete from offers where lang=$1 and version=$2`, l, v)
		}
	}
	a.db.Exec(ctx, `delete from offers o using runtimes r where r.lang=o.lang and r.version=o.version`)
}

// warnOld tells the owner three months before a version in use gets no more
// security fixes.
func (a *app) warnOld(ctx context.Context, rs []runtime) {
	for _, r := range rs {
		t, err := time.Parse("2006-01-02", eol[r.Lang+" "+r.Version])
		if err != nil || time.Until(t) > 90*24*time.Hour {
			continue
		}
		var n int
		a.db.QueryRow(ctx, `select count(*) from sites where version=$1 and lang_of(kind)=$2`, r.Version, r.Lang).Scan(&n)
		if n > 0 {
			a.notify(ctx, a.keepers(ctx, 0, "updates"), "eol:"+r.Lang+r.Version, "warn", fmt.Sprintf("%s %s gets security fixes until %s only. Websites that use it: %d.", langName[r.Lang], r.Version, t.Format("2 Jan 2006"), n), "/updates", true)
		}
	}
}

// softwareLoop checks after a start, then every six hours inside the hours the
// owner allows.
func (a *app) softwareLoop(ctx context.Context) {
	for ; ; time.Sleep(5 * time.Minute) {
		last, err := time.Parse(time.RFC3339, a.setting(ctx, "update_last"))
		first := err != nil
		if !first && !a.needSoftware(ctx, last) && (a.setting(ctx, "auto_updates") == "0" || time.Since(last) < 6*time.Hour || !inHours(a.setting(ctx, "update_hours"), time.Now().Hour())) {
			continue
		}
		if err := a.updateSoftware(ctx); err != nil {
			log.Printf("software updates: %v", err)
		}
		a.checkServerUpdates(ctx)
	}
}

// needSoftware is true while a version that websites can choose is not on the
// server yet, for example after a lost connection during the first download.
func (a *app) needSoftware(ctx context.Context, last time.Time) bool {
	var missing bool
	a.db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM runtimes WHERE enabled AND build='' AND (checked_at IS NULL OR checked_at < now() - interval '4 minutes'))`).Scan(&missing)
	return missing && time.Since(last) > 4*time.Minute
}

func inHours(window string, h int) bool {
	var from, to int
	if n, _ := fmt.Sscanf(window, "%d-%d", &from, &to); n != 2 || from == to {
		return true
	}
	if from < to {
		return h >= from && h < to
	}
	return h >= from || h < to
}

type serverUpdates struct {
	Packages []struct {
		Name     string `json:"name"`
		From     string `json:"from"`
		To       string `json:"to"`
		Security bool   `json:"security"`
	} `json:"packages"`
	Reboot   bool   `json:"reboot"`
	RebootAt string `json:"reboot_at"`
	Running  bool   `json:"running"`
	Failed   bool   `json:"failed"`
}

func (a *app) checkServerUpdates(ctx context.Context) {
	var u serverUpdates
	if err := a.call(ctx, "server.updates", map[string]bool{"refresh": true}, &u); err != nil {
		log.Printf("server updates: %v", err)
		return
	}
	if u.Reboot && u.RebootAt == "" {
		a.notify(ctx, a.keepers(ctx, 0, "updates"), "reboot:"+time.Now().Format("2006-01-02"), "warn", "The server needs a restart to finish a security update. Choose a time under Updates.", "/updates", true)
	}
}

/* ---- API ---- */

func (a *app) listVersions(r *req) (any, error) {
	rs, err := a.runtimes(r.Context())
	out := []map[string]any{}
	for _, x := range rs {
		if x.Enabled {
			out = append(out, map[string]any{"lang": x.Lang, "version": x.Version, "main": x.Main, "eol": x.EOL, "release": x.Release})
		}
	}
	return out, err
}

type updateRow struct {
	At     time.Time `json:"at"`
	What   string    `json:"what"`
	Detail string    `json:"detail"`
	OK     bool      `json:"ok" db:"ok"`
}

func (a *app) software(r *req) (any, error) {
	ctx := r.Context()
	rs, err := a.runtimes(ctx)
	if err != nil {
		return nil, err
	}
	type offer struct {
		Lang    string `json:"lang"`
		Version string `json:"version"`
		EOL     string `json:"eol" db:"-"`
	}
	of, err := rows[offer](ctx, a.db, `select * from offers`)
	if err != nil {
		return nil, err
	}
	for i := range of {
		of[i].EOL = eol[of[i].Lang+" "+of[i].Version]
	}
	sort.Slice(of, func(i, j int) bool {
		if of[i].Lang != of[j].Lang {
			return langOrder[of[i].Lang] < langOrder[of[j].Lang]
		}
		return newer(of[i].Version, of[j].Version)
	})
	hs, err := rows[updateRow](ctx, a.db, `select at,what,detail,ok from updates order by id desc limit 30`)
	return map[string]any{"versions": rs, "offers": of, "history": hs, "auto": a.setting(ctx, "auto_updates") != "0", "hours": a.setting(ctx, "update_hours"),
		"last": a.setting(ctx, "update_last"), "running": a.setting(ctx, "update_state") == "running", "panel": version}, err
}

func (a *app) addVersion(r *req) (any, error) {
	var in spec.Runtime
	if err := r.body(&in); err != nil {
		return nil, err
	}
	in.Version = strings.TrimSpace(in.Version)
	r.detail = langName[in.Lang] + " " + in.Version
	if err := in.Validate(); err != nil {
		return nil, bad("enter a version such as 8.4 for PHP, 24 for Node.js or 3.14 for Python")
	}
	var out struct{ Exists bool }
	if err := a.call(r.Context(), "runtime.exists", in, &out); err != nil {
		return nil, err
	}
	if !out.Exists {
		return nil, bad("%s does not exist as a download", r.detail)
	}
	rt, err := row[runtime](r.Context(), a.db, `insert into runtimes(lang,version) values($1,$2) on conflict (lang,version) do update set enabled=true returning *`, in.Lang, in.Version)
	if err != nil {
		return nil, err
	}
	a.db.Exec(r.Context(), `delete from offers where lang=$1 and version=$2`, in.Lang, in.Version)
	go a.fetch(context.WithoutCancel(r.Context()), rt) // takes minutes; the page shows its progress
	return nil, nil
}

func (a *app) runtime(r *req) (runtime, error) {
	rt, err := row[runtime](r.Context(), a.db, runtimeQ+`where r.id=$1`, r.id("version"))
	r.detail = langName[rt.Lang] + " " + rt.Version
	return rt, err
}

func (a *app) removeVersion(r *req) (any, error) {
	rt, err := a.runtime(r)
	if err != nil {
		return nil, err
	}
	if rt.Main {
		return nil, bad("new websites use this version; make another one the standard first")
	}
	if rt.Sites > 0 {
		return nil, bad("websites that use %s: %d. Move them to another version first.", r.detail, rt.Sites)
	}
	if _, err := a.db.Exec(r.Context(), `delete from runtimes where id=$1`, rt.ID); err != nil {
		return nil, err
	}
	a.db.Exec(r.Context(), `insert into offers values($1,$2) on conflict do nothing`, rt.Lang, rt.Version)
	go a.prune(context.WithoutCancel(r.Context()))
	return nil, nil
}

func (a *app) mainVersion(r *req) (any, error) {
	rt, err := a.runtime(r)
	if err != nil {
		return nil, err
	}
	if rt.Build == "" {
		return nil, bad("wait until this version is downloaded")
	}
	_, err = a.db.Exec(r.Context(), `update runtimes set main=(id=$1) where lang=$2`, rt.ID, rt.Lang)
	return nil, err
}

func (a *app) updateNow(r *req) (any, error) {
	go func() {
		ctx := context.WithoutCancel(r.Context())
		// a person asked, so websites that failed before get another try
		a.db.Exec(ctx, `update sites set failed_build=''`)
		if err := a.updateSoftware(ctx); err != nil {
			log.Printf("software updates: %v", err)
		}
	}()
	time.Sleep(300 * time.Millisecond) // so the page already sees that it runs
	return nil, nil
}

func (a *app) updateSettings(r *req) (any, error) {
	var in struct {
		Auto  bool   `json:"auto"`
		Hours string `json:"hours"`
	}
	if err := r.body(&in); err != nil {
		return nil, err
	}
	var f, t int
	if n, _ := fmt.Sscanf(in.Hours, "%d-%d", &f, &t); in.Hours != "" && (n != 2 || f < 0 || f > 23 || t < 0 || t > 23) {
		return nil, bad("choose the hours")
	}
	on := "0"
	if in.Auto {
		on = "1"
	}
	if err := a.set(r.Context(), "auto_updates", on); err != nil {
		return nil, err
	}
	return nil, a.set(r.Context(), "update_hours", in.Hours)
}

func (a *app) serverUpdateList(r *req) (any, error) {
	var u json.RawMessage
	err := a.call(r.Context(), "server.updates", map[string]bool{"refresh": r.URL.Query().Get("refresh") == "1"}, &u)
	return u, err
}

func (a *app) serverUpgrade(r *req) (any, error) {
	return nil, a.call(r.Context(), "server.upgrade", struct{}{}, nil)
}

func (a *app) serverReboot(r *req) (any, error) {
	var in struct {
		At string `json:"at"`
	}
	if err := r.body(&in); err != nil {
		return nil, err
	}
	r.detail = in.At
	return nil, a.call(r.Context(), "server.reboot", in, nil)
}

/* ---- one website ---- */

func (a *app) siteVersion(r *req) (any, error) {
	s, err := a.site(r, true)
	if err != nil {
		return nil, err
	}
	var in struct{ Version string }
	if err := r.body(&in); err != nil {
		return nil, err
	}
	if a.lang(s.Kind) == "" {
		return nil, bad("this type of website has no version to choose")
	}
	if in.Version == s.Version {
		return nil, bad("%s already uses this version", s.Domain)
	}
	rt, err := a.pick(r.Context(), s.Kind, in.Version)
	if err != nil {
		return nil, err
	}
	r.detail = fmt.Sprintf("%s to %s %s", s.Domain, langName[rt.Lang], rt.Version)
	return nil, a.moveSite(r.Context(), s.ID, rt.Version, rt.Build)
}

// siteBack returns a website to the version or release it had before.
func (a *app) siteBack(r *req) (any, error) {
	s, err := a.site(r, true)
	if err != nil {
		return nil, err
	}
	if s.PrevBuild == "" {
		return nil, bad("there is no earlier version to go back to")
	}
	r.detail = fmt.Sprintf("%s to %s", s.Domain, release(s.PrevBuild))
	from := s.Build
	if err := a.moveSite(r.Context(), s.ID, s.PrevVersion, s.PrevBuild); err != nil {
		return nil, err
	}
	// the release it left does not come back by itself
	_, err = a.db.Exec(r.Context(), `update sites set failed_build=$2 where id=$1`, s.ID, from)
	return nil, err
}

func (a *app) siteAuto(r *req) (any, error) {
	s, err := a.site(r, true)
	if err != nil {
		return nil, err
	}
	var in struct{ On bool }
	if err := r.body(&in); err != nil {
		return nil, err
	}
	r.detail = fmt.Sprintf("%s: %v", s.Domain, in.On)
	_, err = a.db.Exec(r.Context(), `update sites set auto_update=$2,failed_build='' where id=$1`, s.ID, in.On)
	return nil, err
}
