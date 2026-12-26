// Copyright (C) 2026 Marwan Shokry
// SPDX-License-Identifier: AGPL-3.0-only. Additional terms: see NOTICE

package main

import (
	"context"
	"fmt"
	"io"
	"log"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"hostpanel/internal/spec"
)

type backupSite struct {
	ID     int64  `json:"id"`
	Domain string `json:"domain"`
	Kind   string `json:"kind"`
}

type backupDB struct {
	Name string `json:"name"`
	Kind string `json:"kind"`
}

// contents is what an account had when the backup was made.
type contents struct {
	Sites     []backupSite `json:"sites"`
	Databases []backupDB   `json:"databases"`
	Mailboxes []string     `json:"mailboxes"`
}

type backup struct {
	ID       int64     `json:"id"`
	UserID   int64     `json:"user_id"`
	Username string    `json:"username"`
	Kind     string    `json:"kind"` // nightly, manual, or safety: made before a restore
	Snapshot string    `json:"-"`
	At       time.Time `json:"at"`
	Running  bool      `json:"running"`
	Bytes    int64     `json:"bytes"`
	Added    int64     `json:"added"`
	Has      contents  `json:"has"`
	Failed   []string  `json:"failed"`
	Error    string    `json:"error"`
}

func (b backup) usable() bool { return !b.Running && b.Snapshot != "" }

// backUp saves one account and waits for it.
func (a *app) backUp(ctx context.Context, u user, kind string) (backup, error) {
	h := contents{Sites: []backupSite{}, Databases: []backupDB{}, Mailboxes: []string{}}
	in := spec.Backup{ID: u.ID, Username: u.Username, Suspended: u.Off, Databases: []spec.Database{}, Domains: []string{}}
	ss, err := rows[backupSite](ctx, a.db, `select id,domain,kind from sites where user_id=$1 order by domain`, u.ID)
	if err != nil {
		return backup{}, err
	}
	h.Sites = ss
	ds, err := rows[database](ctx, a.db, `select * from databases where user_id=$1 order by name`, u.ID)
	if err != nil {
		return backup{}, err
	}
	for _, d := range ds {
		h.Databases = append(h.Databases, backupDB{d.Name, d.Kind})
		in.Databases = append(in.Databases, d.spec(u.Username))
	}
	ms, err := a.mailOf(ctx, u.ID)
	if err != nil {
		return backup{}, err
	}
	for _, m := range ms {
		in.Domains = append(in.Domains, m.Domain)
		for _, b := range m.Boxes {
			h.Mailboxes = append(h.Mailboxes, b.Local+"@"+m.Domain)
		}
	}
	var id int64
	if err := a.db.QueryRow(ctx, `insert into backups(user_id,username,kind,has) values($1,$2,$3,$4) returning id`, u.ID, u.Username, kind, h).Scan(&id); err != nil {
		return backup{}, err
	}
	return a.finish(ctx, id, "backup.run", in)
}

type backupMade struct {
	Snapshot string
	Bytes    int64
	Added    int64
	Failed   []string
}

func (a *app) finish(ctx context.Context, id int64, op string, in any) (backup, error) {
	var out backupMade
	msg := ""
	runErr := a.call(ctx, op, in, &out)
	if runErr != nil {
		msg = runErr.Error()
	}
	if out.Failed == nil {
		out.Failed = []string{}
	}
	if _, err := a.db.Exec(context.WithoutCancel(ctx), `update backups set running=false,snapshot=$2,bytes=$3,added=$4,failed=$5,error=$6 where id=$1`, id, out.Snapshot, out.Bytes, out.Added, out.Failed, msg); err != nil {
		return backup{}, err
	}
	b, err := row[backup](ctx, a.db, `select * from backups where id=$1`, id)
	if err == nil {
		err = runErr
	}
	return b, err
}

/* ---- every night ---- */

func (a *app) backupSettings(ctx context.Context) (on bool, hour, keep int) {
	return a.setting(ctx, "backup_on") != "0", a.number(ctx, "backup_hour", 3), a.number(ctx, "backup_keep", 14)
}

func (a *app) backupLoop(ctx context.Context) {
	a.db.Exec(ctx, `update backups set running=false,error='it was interrupted' where running`)
	for ; ; time.Sleep(time.Minute) {
		on, hour, _ := a.backupSettings(ctx)
		now := time.Now()
		if !on || now.Hour() < hour || a.setting(ctx, "backup_day") == now.Format("2006-01-02") {
			continue
		}
		if a.setting(ctx, "backup_day") == "" && now.Hour() > hour { // just installed: begin tonight
			a.set(ctx, "backup_day", now.Format("2006-01-02"))
			continue
		}
		a.set(ctx, "backup_day", now.Format("2006-01-02"))
		a.backUpAll(ctx)
	}
}

func (a *app) backUpAll(ctx context.Context) {
	if !a.backingUp.TryLock() {
		return
	}
	defer a.backingUp.Unlock()
	day := time.Now().Format("2006-01-02")
	us, err := rows[user](ctx, a.db, "select "+userCols+"where u.role='customer' order by u.username")
	if err != nil {
		log.Printf("backups: %v", err)
		return
	}
	for _, u := range us {
		b, err := a.backUp(ctx, u, "nightly")
		if err != nil {
			log.Printf("backup of %s: %v", u.Username, err)
			a.notify(ctx, a.keepers(ctx, u.ID, "accounts"), fmt.Sprintf("backup:%d:%s", u.ID, day), "bad", "The backup of "+u.Username+" failed", fmt.Sprintf("/accounts/%d/backups", u.ID), true)
		} else if len(b.Failed) > 0 {
			a.notify(ctx, a.keepers(ctx, u.ID, "accounts"), fmt.Sprintf("backup:%d:%s", u.ID, day), "warn", "The backup of "+u.Username+" is not complete: "+strings.Join(b.Failed, "; "), fmt.Sprintf("/accounts/%d/backups", u.ID), true)
		}
	}
	var id int64
	if err := a.db.QueryRow(ctx, `insert into backups(user_id,username,kind) values(0,'',$1) returning id`, "nightly").Scan(&id); err == nil {
		_, err = a.finish(ctx, id, "backup.server", struct{}{})
		if err != nil {
			a.notify(ctx, a.keepers(ctx, 0, "accounts"), "backup:0:"+day, "bad", "The backup of the panel itself failed", "/backups", true)
		}
	}
	if err := a.forgetOld(ctx); err != nil {
		log.Printf("backups: %v", err)
	}
	a.copyAway(ctx)
}

// forgetOld deletes what is older than the owner wants. The last good backup
// of an account that still exists always stays.
func (a *app) forgetOld(ctx context.Context) error {
	_, _, keep := a.backupSettings(ctx)
	old, err := rows[struct {
		ID       int64
		Snapshot string
	}](ctx, a.db, `select id,snapshot from backups b where not running and at < now()-make_interval(days => $1)
	 and not (snapshot<>'' and (user_id=0 or exists (select 1 from users u where u.id=b.user_id)) and not exists (select 1 from backups n where n.user_id=b.user_id and n.snapshot<>'' and n.id>b.id))`, keep)
	if err != nil || len(old) == 0 {
		return err
	}
	in, ids := spec.Snapshots{IDs: []string{}}, []int64{}
	for _, o := range old {
		ids = append(ids, o.ID)
		if o.Snapshot != "" {
			in.IDs = append(in.IDs, o.Snapshot)
		}
	}
	if err := a.call(ctx, "backup.forget", in, nil); err != nil {
		return err
	}
	_, err = a.db.Exec(ctx, `delete from backups where id=any($1)`, ids)
	return err
}

// copyAway sends new backups to the other place, if there is one.
func (a *app) copyAway(ctx context.Context) {
	var out struct{ On bool }
	err := a.call(ctx, "backup.sync", struct{}{}, &out)
	if err != nil {
		log.Printf("backups: %v", err)
		a.set(ctx, "backup_copy_error", err.Error())
		a.notify(ctx, a.keepers(ctx, 0, "accounts"), "backupcopy:"+time.Now().Format("2006-01-02"), "bad", "Backups could not be copied to the other place", "/backups", true)
		return
	}
	a.set(ctx, "backup_copy_error", "")
	if out.On {
		a.set(ctx, "backup_copy_at", time.Now().UTC().Format(time.RFC3339))
	}
}

/* ---- the owner's page ---- */

func (a *app) serverBackups(r *req) (any, error) {
	ctx := r.Context()
	var info struct {
		Away  *spec.Away `json:"away"`
		Bytes int64      `json:"bytes"`
	}
	if err := a.call(ctx, "backup.info", struct{}{}, &info); err != nil {
		return nil, err
	}
	on, hour, keep := a.backupSettings(ctx)
	last, err := rows[backup](ctx, a.db, `select distinct on (user_id) * from backups where user_id=0 or exists (select 1 from users u where u.id=user_id) order by user_id, id desc`)
	if err != nil {
		return nil, err
	}
	none, err := rows[struct {
		ID       int64  `json:"id"`
		Username string `json:"username"`
	}](ctx, a.db, `select id,username from users u where role='customer' and not exists (select 1 from backups b where b.user_id=u.id) order by username`)
	busy := !a.backingUp.TryLock()
	if !busy {
		a.backingUp.Unlock()
	}
	zone, _ := time.Now().Zone()
	return map[string]any{"on": on, "hour": hour, "keep": keep, "bytes": info.Bytes, "away": info.Away, "last": last, "none": none, "running": busy, "zone": zone,
		"copy_at": a.setting(ctx, "backup_copy_at"), "copy_error": a.setting(ctx, "backup_copy_error")}, err
}

func (a *app) saveBackups(r *req) (any, error) {
	var in struct {
		On   bool `json:"on"`
		Hour int  `json:"hour"`
		Keep int  `json:"keep"`
	}
	if err := r.body(&in); err != nil {
		return nil, err
	}
	if in.Hour < 0 || in.Hour > 23 || in.Keep < 1 || in.Keep > 365 {
		return nil, bad("keep backups for 1 to 365 days")
	}
	on := "0"
	if in.On {
		on = "1"
	}
	for k, v := range map[string]string{"backup_on": on, "backup_hour": strconv.Itoa(in.Hour), "backup_keep": strconv.Itoa(in.Keep)} {
		if err := a.set(r.Context(), k, v); err != nil {
			return nil, err
		}
	}
	return nil, nil
}

func (a *app) backUpNow(r *req) (any, error) {
	if !a.backingUp.TryLock() {
		return nil, bad("backups are already being made")
	}
	a.backingUp.Unlock()
	go a.backUpAll(context.WithoutCancel(r.Context()))
	time.Sleep(200 * time.Millisecond)
	return nil, nil
}

func (a *app) backupPlace(r *req) (any, error) {
	var in spec.Away
	if err := r.body(&in); err != nil {
		return nil, err
	}
	in.Endpoint = strings.TrimRight(strings.TrimSpace(in.Endpoint), "/")
	r.detail = in.Bucket
	if err := in.Validate(); err != nil {
		return nil, bad("%s", err)
	}
	if err := a.call(r.Context(), "backup.place", in, nil); err != nil {
		return nil, bad("%s", err)
	}
	a.set(r.Context(), "backup_copy_error", "")
	if in.Bucket != "" {
		go a.copyAway(context.WithoutCancel(r.Context()))
	}
	return nil, nil
}

func (a *app) backupKey(r *req) (any, error) {
	var in struct {
		Key  string     `json:"key"`
		Away *spec.Away `json:"away"`
	}
	err := a.call(r.Context(), "backup.info", struct{}{}, &in)
	return map[string]string{"key": in.Key}, err
}

/* ---- one account ---- */

const ownBackups = 5 // that a customer can start in one day

func (a *app) listBackups(r *req) (any, error) {
	u, err := a.open(r, r.id("id"))
	if err != nil {
		return nil, err
	}
	bs, err := rows[backup](r.Context(), a.db, `select * from backups where user_id=$1 order by id desc`, u.ID)
	on, hour, keep := a.backupSettings(r.Context())
	return map[string]any{"backups": bs, "on": on, "hour": hour, "keep": keep}, err
}

func (a *app) makeBackup(r *req) (any, error) {
	u, err := a.hosting(r, r.id("id"))
	if err != nil {
		return nil, err
	}
	r.detail = u.Username
	var busy bool
	var n int
	if err := a.db.QueryRow(r.Context(), `select coalesce(bool_or(running),false), count(*) filter (where kind='manual' and at>now()-interval '1 day') from backups where user_id=$1`, u.ID).Scan(&busy, &n); err != nil {
		return nil, err
	}
	if busy {
		return nil, bad("a backup is being made already")
	}
	if n >= ownBackups && !r.me.wholeServer() {
		return nil, bad("you can make %d backups a day; the server makes one every night too", ownBackups)
	}
	ctx := context.WithoutCancel(r.Context())
	go func() {
		if _, err := a.backUp(ctx, u, "manual"); err != nil {
			log.Printf("backup of %s: %v", u.Username, err)
			return
		}
		a.copyAway(ctx)
	}()
	time.Sleep(200 * time.Millisecond)
	return nil, nil
}

func (a *app) aBackup(r *req, change bool) (backup, user, error) {
	b, err := row[backup](r.Context(), a.db, `select * from backups where id=$1`, r.id("backup"))
	if err != nil || b.UserID == 0 {
		return b, user{}, errDenied
	}
	var u user
	if change {
		u, err = a.hosting(r, b.UserID)
	} else {
		u, err = a.open(r, b.UserID)
	}
	if err == nil && !b.usable() {
		err = bad("this backup cannot be used")
	}
	return b, u, err
}

// needs is the menu someone must be able to change to put a thing back.
var needs = map[string]string{"website": "files", "database": "databases", "mailbox": "email"}

func (a *app) restoreBackup(r *req) (any, error) {
	b, u, err := a.aBackup(r, true)
	if err != nil {
		return nil, err
	}
	var in struct {
		What string `json:"what"`
		Name string `json:"name"`
	}
	if err := r.body(&in); err != nil {
		return nil, err
	}
	r.detail = in.Name
	if needs[in.What] == "" || !r.me.may(needs[in.What], true) {
		return nil, userErr{403, "you do not have access to this"}
	}
	ctx := context.WithoutCancel(r.Context())
	out := spec.Restore{Account: u.ID, Username: u.Username, Snapshot: b.Snapshot, What: in.What}
	switch in.What {
	case "website":
		i := slices.IndexFunc(b.Has.Sites, func(s backupSite) bool { return s.Domain == in.Name })
		if i < 0 {
			return nil, bad("this backup does not have %s", in.Name)
		}
		s, err := row[site](ctx, a.db, siteQ+"where s.user_id=$1 and s.domain=$2", u.ID, in.Name)
		if err != nil {
			return nil, bad("add %s as a %s website first; then its files can be put back", in.Name, b.Has.Sites[i].Kind)
		}
		if s.Kind != b.Has.Sites[i].Kind {
			return nil, bad("%s was another type of website then", in.Name)
		}
		if err := a.calm(ctx, s.ID); err != nil {
			return nil, err
		}
		defer a.siteLock(s.ID)()
		sp := s.spec()
		out.Site, out.SourceID = &sp, b.Has.Sites[i].ID
	case "database":
		i := slices.IndexFunc(b.Has.Databases, func(d backupDB) bool { return d.Name == in.Name })
		if i < 0 {
			return nil, bad("this backup does not have %s", in.Name)
		}
		if slices.ContainsFunc(b.Failed, func(f string) bool { return strings.HasPrefix(f, "database "+in.Name+":") }) {
			return nil, bad("%s could not be saved in this backup", in.Name)
		}
		d, err := row[database](ctx, a.db, `select * from databases where user_id=$1 and name=$2 and kind=$3`, u.ID, in.Name, b.Has.Databases[i].Kind)
		if err != nil {
			return nil, bad("make the database %s again first; then its data can be put back", in.Name)
		}
		out.Database = d.spec(u.Username)
	case "mailbox":
		if !slices.Contains(b.Has.Mailboxes, in.Name) {
			return nil, bad("this backup does not have %s", in.Name)
		}
		var n int
		if err := a.db.QueryRow(ctx, `select count(*) from mailboxes b join mail_domains d on d.id=b.domain_id where d.user_id=$1 and b.local||'@'||d.domain=$2`, u.ID, in.Name).Scan(&n); err != nil {
			return nil, err
		}
		if n == 0 {
			return nil, bad("make the mailbox %s again first; then its messages can be put back", in.Name)
		}
		out.Mailbox = in.Name
	}
	if in.What != "mailbox" { // that one only adds, so there is nothing to lose
		if sb, err := a.backUp(ctx, u, "safety"); err != nil {
			return nil, fmt.Errorf("nothing was changed, because the present state could not be saved first: %w", err)
		} else if len(sb.Failed) > 0 && in.What == "database" && strings.HasPrefix(strings.Join(sb.Failed, "\n"), "database "+in.Name+":") {
			log.Printf("restore of %s: %v", in.Name, sb.Failed) // it is broken; that may be why they restore it
		}
	}
	var res struct {
		Added int `json:"added"`
	}
	if err := a.call(ctx, "backup.restore", out, &res); err != nil {
		return nil, err
	}
	if in.What == "database" { // WordPress may still have the newer data in its cache
		if x, err := row[struct{ ID int64 }](ctx, a.db, `select s.id from sites s join databases d on d.site_id=s.id where d.name=$1 and s.redis and s.kind='wordpress'`, in.Name); err == nil {
			if err := a.applySite(ctx, x.ID); err != nil {
				return nil, err
			}
		}
	}
	return res, nil
}

func (a *app) downloadBackup(w http.ResponseWriter, hr *http.Request) {
	me, sess, err := a.session(hr)
	if err != nil {
		http.Error(w, "please sign in", 401)
		return
	}
	r := &req{Request: hr, w: w, me: me, sess: sess}
	if !me.may("backups", true) || !me.may("files", true) {
		http.Error(w, "you do not have access to this", 403)
		return
	}
	b, u, err := a.aBackup(r, false)
	name := hr.URL.Query().Get("website")
	i := slices.IndexFunc(b.Has.Sites, func(s backupSite) bool { return s.Domain == name })
	if err != nil || i < 0 {
		http.Error(w, "not found", 404)
		return
	}
	res, err := a.stream(hr.Context(), "backup.download", spec.Restore{Account: u.ID, Username: u.Username, Snapshot: b.Snapshot, SourceID: b.Has.Sites[i].ID})
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	defer res.Body.Close()
	a.log(hr, me.Username, u.ID, "Downloaded backup", name, nil)
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s-%s.zip"`, name, b.At.Format("2006-01-02")))
	if _, err := io.Copy(w, res.Body); err != nil {
		panic(http.ErrAbortHandler)
	}
}
