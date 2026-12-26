// Copyright (C) 2026 Marwan Shokry
// SPDX-License-Identifier: AGPL-3.0-only. Additional terms: see NOTICE

package main

import (
	"context"
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"

	"hostpanel/internal/spec"
)

/* ---- when a job runs: the five fields of cron ---- */

type schedule struct {
	min, hour, dom, month, dow uint64
	anyDay                     bool // one of the day fields is "*", so both must match
}

var shortcuts = map[string]string{"@hourly": "0 * * * *", "@daily": "0 0 * * *", "@midnight": "0 0 * * *", "@weekly": "0 0 * * 0", "@monthly": "0 0 1 * *", "@yearly": "0 0 1 1 *", "@annually": "0 0 1 1 *"}

func parseSchedule(s string) (schedule, error) {
	var c schedule
	if x, ok := shortcuts[strings.TrimSpace(s)]; ok {
		s = x
	}
	f := strings.Fields(s)
	if len(f) != 5 {
		return c, bad("a schedule has five parts: minute, hour, day, month and weekday")
	}
	var err error
	field := func(s string, lo, hi int, name string) uint64 {
		var bits uint64
		for _, part := range strings.Split(s, ",") {
			rng, step, hasStep := strings.Cut(part, "/")
			n := 1
			if hasStep {
				var e error
				if n, e = strconv.Atoi(step); e != nil || n < 1 {
					err = bad("the %s %q is not valid", name, part)
					return 0
				}
			}
			a, b := lo, hi
			if rng != "*" {
				x, y, isRange := strings.Cut(rng, "-")
				var e1, e2 error
				a, e1 = strconv.Atoi(x)
				b = a
				if isRange {
					b, e2 = strconv.Atoi(y)
				} else if hasStep {
					b = hi
				}
				if e1 != nil || e2 != nil || a < lo || b > hi || a > b {
					err = bad("the %s %q is not valid; use %d to %d", name, part, lo, hi)
					return 0
				}
			}
			for i := a; i <= b; i += n {
				bits |= 1 << i
			}
		}
		return bits
	}
	c.min, c.hour = field(f[0], 0, 59, "minute"), field(f[1], 0, 23, "hour")
	c.dom, c.month, c.dow = field(f[2], 1, 31, "day"), field(f[3], 1, 12, "month"), field(f[4], 0, 7, "weekday")
	if c.dow&(1<<7) != 0 { // 7 is Sunday too
		c.dow |= 1
	}
	c.anyDay = strings.HasPrefix(f[2], "*") || strings.HasPrefix(f[4], "*")
	return c, err
}

func (c schedule) due(t time.Time) bool {
	dom, dow := c.dom&(1<<t.Day()) != 0, c.dow&(1<<int(t.Weekday())) != 0
	day := dom || dow
	if c.anyDay {
		day = dom && dow
	}
	return c.min&(1<<t.Minute()) != 0 && c.hour&(1<<t.Hour()) != 0 && c.month&(1<<int(t.Month())) != 0 && day
}

// next is the first time after t, or zero when it never comes.
func (c schedule) next(t time.Time) time.Time {
	t = t.Truncate(time.Minute).Add(time.Minute)
	for end := t.AddDate(5, 0, 0); t.Before(end); {
		switch {
		case c.month&(1<<int(t.Month())) == 0:
			t = time.Date(t.Year(), t.Month()+1, 1, 0, 0, 0, 0, t.Location())
		case c.hour&(1<<t.Hour()) == 0 || !c.due(time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), firstBit(c.min), 0, 0, t.Location())):
			t = t.Truncate(time.Hour).Add(time.Hour)
		case c.due(t):
			return t
		default:
			t = t.Add(time.Minute)
		}
	}
	return time.Time{}
}

func firstBit(b uint64) int {
	for i := range 60 {
		if b&(1<<i) != 0 {
			return i
		}
	}
	return 0
}

/* ---- jobs of a website ---- */

type job struct {
	ID         int64      `json:"id"`
	SiteID     int64      `json:"site_id"`
	Domain     string     `json:"domain"`
	Name       string     `json:"name"`
	Schedule   string     `json:"schedule"`
	Command    string     `json:"command"`
	Enabled    bool       `json:"enabled"`
	Running    bool       `json:"running"`
	LastAt     *time.Time `json:"last_at"`
	LastExit   *int       `json:"last_exit"`
	LastMS     *int64     `json:"last_ms" db:"last_ms"`
	LastOutput string     `json:"last_output"`
	NextAt     *time.Time `json:"next_at" db:"-"`
}

func (a *app) listJobs(r *req) (any, error) {
	u, err := a.open(r, r.id("id"))
	if err != nil {
		return nil, err
	}
	js, err := rows[job](r.Context(), a.db, `select j.*,s.domain from jobs j join sites s on s.id=j.site_id where s.user_id=$1 order by s.domain,j.name`, u.ID)
	for i := range js {
		if c, e := parseSchedule(js[i].Schedule); e == nil && js[i].Enabled {
			if n := c.next(time.Now()); !n.IsZero() {
				js[i].NextAt = &n
			}
		}
	}
	zone, off := time.Now().Zone()
	return map[string]any{"jobs": js, "zone": fmt.Sprintf("%s (UTC%+d)", zone, off/3600)}, err
}

func (a *app) saveJob(r *req) (any, error) {
	s, err := a.site(r, true)
	if err != nil {
		return nil, err
	}
	var in job
	if err := r.body(&in); err != nil {
		return nil, err
	}
	in.Name, in.Command = strings.TrimSpace(in.Name), strings.TrimSpace(in.Command)
	r.detail = s.Domain + ": " + in.Name
	if in.Name == "" || len(in.Name) > 60 || in.Command == "" || len(in.Command) > 2000 {
		return nil, bad("enter a name and a command")
	}
	c, err := parseSchedule(in.Schedule)
	if err != nil {
		return nil, err
	}
	if c.next(time.Now()).IsZero() {
		return nil, bad("this schedule never comes")
	}
	if in.ID != 0 {
		t, err := a.db.Exec(r.Context(), `update jobs set name=$1,schedule=$2,command=$3,enabled=$4 where id=$5 and site_id=$6`, in.Name, in.Schedule, in.Command, in.Enabled, in.ID, s.ID)
		if err == nil && t.RowsAffected() == 0 {
			err = errDenied
		}
		return nil, err
	}
	var n int
	if err := a.db.QueryRow(r.Context(), `select count(*) from jobs where site_id=$1`, s.ID).Scan(&n); err != nil {
		return nil, err
	}
	if n >= 50 {
		return nil, bad("a website can have at most 50 jobs")
	}
	_, err = a.db.Exec(r.Context(), `insert into jobs(site_id,name,schedule,command,enabled) values($1,$2,$3,$4,$5)`, s.ID, in.Name, in.Schedule, in.Command, in.Enabled)
	return nil, err
}

func (a *app) job(r *req) (job, site, error) {
	j, err := row[job](r.Context(), a.db, `select j.*,s.domain from jobs j join sites s on s.id=j.site_id where j.id=$1`, r.id("job"))
	if err != nil {
		return j, site{}, errDenied
	}
	s, err := row[site](r.Context(), a.db, siteQ+"where s.id=$1", j.SiteID)
	if err != nil {
		return j, s, err
	}
	r.detail = s.Domain + ": " + j.Name
	_, err = a.hosting(r, s.UserID)
	return j, s, err
}

func (a *app) deleteJob(r *req) (any, error) {
	j, _, err := a.job(r)
	if err != nil {
		return nil, err
	}
	_, err = a.db.Exec(r.Context(), `delete from jobs where id=$1`, j.ID)
	return nil, err
}

func (a *app) runJobNow(r *req) (any, error) {
	j, s, err := a.job(r)
	if err != nil {
		return nil, err
	}
	if s.Off {
		return nil, bad("this website is off")
	}
	go a.runJob(context.WithoutCancel(r.Context()), j, s)
	time.Sleep(200 * time.Millisecond)
	return nil, nil
}

// runJob runs one job, unless its last run is still going.
func (a *app) runJob(ctx context.Context, j job, s site) {
	t, err := a.db.Exec(ctx, `update jobs set running=true,last_at=now() where id=$1 and not running`, j.ID)
	if err != nil || t.RowsAffected() == 0 {
		return
	}
	a.jobSlots <- true
	defer func() { <-a.jobSlots }()
	var out struct {
		Exit   int
		Output string
		MS     int64
	}
	if err := a.call(ctx, "job.run", struct {
		Site    spec.Site `json:"site"`
		Command string    `json:"command"`
	}{s.spec(), j.Command}, &out); err != nil {
		out.Exit, out.Output = 255, err.Error()
	}
	if _, err := a.db.Exec(ctx, `update jobs set running=false,last_exit=$2,last_ms=$3,last_output=$4 where id=$1`, j.ID, out.Exit, out.MS, out.Output); err != nil {
		log.Printf("job %d: %v", j.ID, err)
	}
}

func (a *app) jobLoop(ctx context.Context) {
	a.db.Exec(ctx, `update jobs set running=false`)
	for {
		now := time.Now()
		time.Sleep(time.Until(now.Truncate(time.Minute).Add(time.Minute)))
		now = time.Now()
		js, err := rows[job](ctx, a.db, `select j.*,s.domain from jobs j join sites s on s.id=j.site_id where j.enabled and s.paused_by='' and not is_off(s.user_id)`)
		if err != nil {
			log.Printf("jobs: %v", err)
			continue
		}
		for _, j := range js {
			c, err := parseSchedule(j.Schedule)
			if err != nil || !c.due(now) {
				continue
			}
			s, err := row[site](ctx, a.db, siteQ+"where s.id=$1", j.SiteID)
			if err == nil {
				go a.runJob(ctx, j, s)
			}
		}
	}
}
