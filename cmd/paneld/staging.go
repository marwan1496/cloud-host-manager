// Copyright (C) 2026 Marwan Shokry
// SPDX-License-Identifier: AGPL-3.0-only. Additional terms: see NOTICE

package main

import (
	"context"
	"fmt"
	"slices"

	"hostpanel/internal/spec"
)

// mayCopy: a copy has the files and the databases of a website.
func mayCopy(r *req) error {
	if !r.me.may("files", true) || !r.me.may("databases", true) {
		return userErr{403, "this needs access to files and databases too"}
	}
	return nil
}

// copySite makes a staging copy: the same website at another address, with its
// own files and its own databases.
func (a *app) copySite(r *req) (any, error) {
	s, err := a.site(r, true)
	if err != nil {
		return nil, err
	}
	if err := mayCopy(r); err != nil {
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
	r.detail = s.Domain + " to " + d
	switch {
	case s.Kind == "n8n":
		return nil, bad("an n8n website cannot be copied")
	case s.StagingOf != nil:
		return nil, bad("this is a staging copy already; make the copy from the live website")
	case s.DiskFull:
		return nil, bad("the storage of the package is full")
	}
	ctx := context.WithoutCancel(r.Context())
	if err := a.calm(ctx, s.ID); err != nil {
		return nil, err
	}
	u, err := a.hosting(r, s.UserID)
	if err != nil {
		return nil, err
	}
	defer a.siteLock(s.ID)()
	all, err := rows[database](ctx, a.db, dbQ+`where user_id=$1 order by id`, u.ID)
	if err != nil {
		return nil, err
	}
	var dbs []database
	c := spec.Copy{From: s.spec(), Databases: []spec.Pair{}, Others: []string{}}
	for _, x := range all {
		c.Others = append(c.Others, x.Name)
		if x.SiteID != nil && *x.SiteID == s.ID && x.Kind != "mongo" {
			dbs = append(dbs, x)
		}
	}
	var n site
	if err := func() error { // the limits and the name, one request at a time
		a.change.Lock()
		defer a.change.Unlock()
		if err := a.free(ctx, d, u.ID); err != nil {
			return err
		}
		if err := a.room(ctx, u, "websites", "max_sites", "select count(*) from sites where user_id=$1"); err != nil {
			return err
		}
		if len(dbs) > 0 {
			if err := a.room(ctx, u, "databases", "max_databases", fmt.Sprintf("select %d+count(*) from databases where user_id=$1", len(dbs)-1)); err != nil {
				return err
			}
		}
		var id int64
		if err := a.db.QueryRow(ctx, `insert into sites(user_id,domain,kind,port,version,build,custom_conf,redis,staging_of,paused_by)
		 select $1,$2,s.kind,p,s.version,s.build,s.custom_conf,s.redis,s.id,'client' from sites s, generate_series(20000,29999) p where s.id=$3 and p not in (select port from sites) limit 1 returning id`, u.ID, d, s.ID).Scan(&id); err != nil {
			return err
		}
		var err error
		n, err = row[site](ctx, a.db, siteQ+"where s.id=$1", id)
		return err
	}(); err != nil {
		return nil, err
	}
	defer a.siteLock(n.ID)()
	made := []database{}
	undo := func(err error) (any, error) { // leave nothing half made
		if e := a.removeSite(ctx, n); e != nil {
			return nil, fmt.Errorf("%w (and cleaning up failed: %v)", err, e)
		}
		for _, m := range made {
			a.removeDatabase(ctx, u.Username, m)
		}
		return nil, err
	}
	for i, x := range dbs {
		m, pw := database{Name: fmt.Sprintf("%s_st%d", u.Username, n.ID), Kind: x.Kind}, randSecret(32)
		if i > 0 {
			m.Name += fmt.Sprintf("x%d", i)
		}
		if err := a.addDatabase(ctx, u, m.Kind, m.Name, pw, n.ID); err != nil {
			return undo(err)
		}
		made = append(made, m)
		if _, err := a.db.Exec(ctx, `update databases set copied=true,copy_of=$2 where name=$1`, m.Name, x.ID); err != nil {
			return undo(err)
		}
		to := m.spec(u.Username)
		to.Password = pw
		c.Databases = append(c.Databases, spec.Pair{From: x.spec(u.Username), To: to})
	}
	if c.Room, err = a.storageLeft(ctx, u); err != nil {
		return undo(err)
	}
	c.To = n.spec()
	c.To.Suspended = s.PausedBy != "" // a website that is off gets a copy that is off
	var out struct {
		Left []string `json:"left"`
	}
	if err := a.call(ctx, "site.copy", c, &out); err != nil {
		return undo(err)
	}
	res := map[string]any{"id": n.ID, "left": out.Left}
	if len(out.Left) == 0 && !c.To.Suspended {
		if _, err := a.db.Exec(ctx, `update sites set paused_by='' where id=$1`, n.ID); err != nil {
			return nil, err
		}
	}
	if err := a.ensureZone(ctx, u.ID, d); err != nil {
		res["warning"] = "the copy works, but its DNS zone was not made: " + err.Error()
	}
	return res, nil
}

// storageLeft is what a package still allows, in bytes; 0 is no limit.
func (a *app) storageLeft(ctx context.Context, u user) (int64, error) {
	var left int64
	err := a.db.QueryRow(ctx, `select case when p.disk_mb=0 then 0 else greatest(1,p.disk_mb*1048576::bigint-u.disk_used) end from users u join plans p on p.id=u.plan_id where u.id=$1`, u.ID).Scan(&left)
	return left, err
}

// putLive puts the files of a staging copy, and its data if asked, in the
// place of the live website. What was live is saved first.
func (a *app) putLive(r *req) (any, error) {
	s, err := a.site(r, true)
	if err != nil {
		return nil, err
	}
	if err := mayCopy(r); err != nil {
		return nil, err
	}
	var in struct{ Database bool }
	if err := r.body(&in); err != nil {
		return nil, err
	}
	if s.StagingOf == nil {
		return nil, bad("this website is not a staging copy")
	}
	ctx := context.WithoutCancel(r.Context())
	if err := a.calm(ctx, s.ID, *s.StagingOf); err != nil {
		return nil, err
	}
	defer a.siteLock(*s.StagingOf)()
	defer a.siteLock(s.ID)()
	l, err := row[site](ctx, a.db, siteQ+"where s.id=$1 and s.user_id=$2", *s.StagingOf, s.UserID)
	if err != nil {
		return nil, bad("the live website does not exist any more")
	}
	r.detail = s.Domain + " to " + l.Domain
	u, err := a.hosting(r, s.UserID)
	if err != nil {
		return nil, err
	}
	copies, err := rows[database](ctx, a.db, dbQ+`where site_id=$1 order by id`, s.ID)
	if err != nil {
		return nil, err
	}
	lives, err := rows[database](ctx, a.db, dbQ+`where user_id=$1`, u.ID)
	if err != nil {
		return nil, err
	}
	c := spec.Copy{From: s.spec(), To: l.spec(), Live: true, HTTPS: l.HTTPS, Databases: []spec.Pair{}, Others: []string{}}
	names := []string{}
	for _, m := range copies {
		c.Others = append(c.Others, m.Name)
		i := slices.IndexFunc(lives, func(x database) bool { return m.CopyOf != nil && x.ID == *m.CopyOf })
		if in.Database && i >= 0 {
			c.Databases = append(c.Databases, spec.Pair{From: m.spec(u.Username), To: lives[i].spec(u.Username)})
			names = append(names, lives[i].Name)
		}
	}
	if in.Database && len(names) == 0 {
		return nil, bad("this staging copy has no database of its own; put only the files live")
	}
	if c.Room, err = a.storageLeft(ctx, u); err != nil {
		return nil, err
	}
	b, err := a.backUp(ctx, u, "safety")
	if err == nil {
		for _, f := range b.Failed {
			if slices.ContainsFunc(names, func(n string) bool { return len(f) > 10+len(n) && f[9:10+len(n)] == n+":" }) {
				err = fmt.Errorf("%s", f)
			}
		}
	}
	if err != nil {
		return nil, fmt.Errorf("nothing was changed, because the live website could not be saved first: %w", err)
	}
	if err := a.call(ctx, "site.copy", c, nil); err != nil {
		return nil, err
	}
	if l.Cache != 0 { // visitors must not see the old pages
		a.db.Exec(ctx, `update sites set cache_gen=extract(epoch from now())::int where id=$1`, l.ID)
		if l, err = row[site](ctx, a.db, siteQ+"where s.id=$1", l.ID); err == nil {
			err = a.call(ctx, "site.apply", l.spec(), nil)
		}
	}
	return nil, err
}
