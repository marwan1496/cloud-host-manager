// Copyright (C) 2026 Marwan Shokry
// SPDX-License-Identifier: AGPL-3.0-only. Additional terms: see NOTICE

package main

import (
	"context"
	"strconv"
	"strings"
	"time"

	"hostpanel/internal/spec"
)

type worker struct {
	ID       int64      `json:"id"`
	SiteID   int64      `json:"site_id"`
	Domain   string     `json:"domain"`
	Name     string     `json:"name"`
	Command  string     `json:"command"`
	Enabled  bool       `json:"enabled"`
	State    string     `json:"state" db:"-"` // running, crashing or off
	Restarts string     `json:"restarts" db:"-"`
	Since    *time.Time `json:"since" db:"-"`
}

const maxWorkers = 5 // of one website

const workerQ = `select w.*,s.domain from workers w join sites s on s.id=w.site_id `

type sideState struct {
	State []string `json:"state"`
	Logs  string   `json:"logs"`
}

func (a *app) sideState(ctx context.Context, s site, id int64) (sideState, error) {
	var out sideState
	err := a.call(ctx, "side.state", map[string]any{"site": s.spec(), "id": id}, &out)
	return out, err
}

func (a *app) listWorkers(r *req) (any, error) {
	u, err := a.open(r, r.id("id"))
	if err != nil {
		return nil, err
	}
	ws, err := rows[worker](r.Context(), a.db, workerQ+`where s.user_id=$1 order by s.domain,w.name`, u.ID)
	if err != nil {
		return nil, err
	}
	sites := map[int64]site{}
	for i := range ws {
		w := &ws[i]
		s, ok := sites[w.SiteID]
		if !ok {
			if s, err = row[site](r.Context(), a.db, siteQ+"where s.id=$1", w.SiteID); err != nil {
				return nil, err
			}
			sites[w.SiteID] = s
		}
		w.State = "off"
		if s.Off || !w.Enabled {
			continue
		}
		if st, err := a.sideState(r.Context(), s, w.ID); err == nil && len(st.State) > 0 {
			w.State, w.Restarts = "crashing", ""
			for _, x := range st.State { // systemd prints them in its own order
				at, isTime := strings.CutPrefix(x, "@")
				switch {
				case x == "active":
					w.State = "running"
				case isTime:
					if n, err := strconv.ParseInt(at, 10, 64); err == nil {
						t := time.Unix(n, 0)
						w.Since = &t
					}
				case strings.Trim(x, "0123456789") == "" && x != "":
					w.Restarts = x
				}
			}
			if w.State == "running" && w.Restarts != "0" && w.Since != nil && time.Since(*w.Since) < 30*time.Second {
				w.State = "crashing"
			}
		}
	}
	return ws, nil
}

func (a *app) saveWorker(r *req) (any, error) {
	s, err := a.site(r, true)
	if err != nil {
		return nil, err
	}
	var in worker
	if err := r.body(&in); err != nil {
		return nil, err
	}
	in.Name, in.Command = strings.TrimSpace(in.Name), strings.TrimSpace(in.Command)
	r.detail = s.Domain + ": " + in.Name
	if in.Name == "" || len(in.Name) > 60 || in.Command == "" || len(in.Command) > 2000 || strings.ContainsRune(in.Command, 0) {
		return nil, bad("enter a name and a command")
	}
	if spec.Lang(s.Kind, false) == "" {
		return nil, bad("workers run inside a PHP, Node.js or Python website")
	}
	ctx := context.WithoutCancel(r.Context())
	if in.ID != 0 {
		t, err := a.db.Exec(ctx, `update workers set name=$1,command=$2,enabled=$3 where id=$4 and site_id=$5`, in.Name, in.Command, in.Enabled, in.ID, s.ID)
		if err == nil && t.RowsAffected() == 0 {
			err = errDenied
		}
		if err != nil {
			return nil, err
		}
	} else {
		t, err := a.db.Exec(ctx, `insert into workers(site_id,name,command,enabled) select $1,$2,$3,$4 where (select count(*) from workers where site_id=$1)<$5`, s.ID, in.Name, in.Command, in.Enabled, maxWorkers)
		if err == nil && t.RowsAffected() == 0 {
			err = bad("a website can have at most %d workers", maxWorkers)
		}
		if err != nil {
			return nil, err
		}
	}
	return nil, a.applySite(ctx, s.ID)
}

func (a *app) worker(r *req) (worker, site, error) {
	w, err := row[worker](r.Context(), a.db, workerQ+`where w.id=$1`, r.id("worker"))
	if err != nil {
		return w, site{}, errDenied
	}
	s, err := row[site](r.Context(), a.db, siteQ+"where s.id=$1", w.SiteID)
	if err != nil {
		return w, s, err
	}
	r.detail = s.Domain + ": " + w.Name
	_, err = a.hosting(r, s.UserID)
	return w, s, err
}

func (a *app) deleteWorker(r *req) (any, error) {
	w, s, err := a.worker(r)
	if err != nil {
		return nil, err
	}
	ctx := context.WithoutCancel(r.Context())
	if _, err := a.db.Exec(ctx, `delete from workers where id=$1`, w.ID); err != nil {
		return nil, err
	}
	return nil, a.applySite(ctx, s.ID)
}

func (a *app) restartWorker(r *req) (any, error) {
	w, s, err := a.worker(r)
	if err != nil {
		return nil, err
	}
	return nil, a.call(r.Context(), "side.restart", map[string]any{"site": s.spec(), "id": w.ID}, nil)
}

func (a *app) workerLogs(r *req) (any, error) {
	w, s, err := a.worker(r)
	if err != nil {
		return nil, err
	}
	st, err := a.sideState(r.Context(), s, w.ID)
	return map[string]string{"logs": st.Logs}, err
}

// redisSite gives a website a Redis-type cache of its own, or takes it away.
func (a *app) redisSite(r *req) (any, error) {
	s, err := a.site(r, true)
	if err != nil {
		return nil, err
	}
	var in struct{ On bool }
	if err := r.body(&in); err != nil {
		return nil, err
	}
	r.detail = s.Domain + map[bool]string{true: " on", false: " off"}[in.On]
	if s.Kind == "static" || s.Kind == "n8n" {
		return nil, bad("this type of website does not use a cache")
	}
	ctx := context.WithoutCancel(r.Context())
	set := func(on bool) error {
		if _, err := a.db.Exec(ctx, `update sites set redis=$2 where id=$1`, s.ID, on); err != nil {
			return err
		}
		return a.applySite(ctx, s.ID)
	}
	if s.Kind == "wordpress" && !in.On { // first WordPress lets go of it
		s.Redis = false
		if err := a.call(ctx, "site.wpcache", s.spec(), nil); err != nil {
			return nil, err
		}
	}
	if err := set(in.On); err != nil {
		return nil, err
	}
	if s.Kind == "wordpress" && in.On {
		s.Redis = true
		if err := a.call(ctx, "site.wpcache", s.spec(), nil); err != nil {
			set(false)
			return nil, bad("%s", err)
		}
	}
	return map[string]string{"host": s.spec().Unit() + "-cache", "port": "6379"}, nil
}
