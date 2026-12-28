// Copyright (C) 2026 Marwan Shokry
// SPDX-License-Identifier: AGPL-3.0-only. Additional terms: see NOTICE

package main

import (
	"context"
	"crypto/sha256"
	"fmt"
	"log"
	"os"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"hostpanel/internal/spec"
)

/* ---- alerts: a problem opens one, and its end closes it ---- */

func (a *app) alert(ctx context.Context, key, level, body, link string, to []int64) {
	var id int64
	err := a.db.QueryRow(ctx, `insert into alerts(key,level,body,link) values($1,$2,$3,$4) on conflict (key) where ended_at is null do nothing returning id`, key, level, body, link).Scan(&id)
	if err == nil {
		a.notify(ctx, to, fmt.Sprintf("alert:%d", id), level, body, link, true)
	}
}

func (a *app) clear(ctx context.Context, key, body, link string, to []int64) {
	var id int64
	err := a.db.QueryRow(ctx, `update alerts set ended_at=now() where key=$1 and ended_at is null returning id`, key).Scan(&id)
	if err == nil {
		a.notify(ctx, to, fmt.Sprintf("clear:%d", id), "info", body, link, false)
	}
}

/* ---- every minute ---- */

type watch struct {
	last spec.Status
	at   time.Time
	high map[string]int // minutes in a row
}

func (a *app) monitorLoop(ctx context.Context) {
	w := watch{high: map[string]int{}}
	for {
		start := time.Now()
		a.watchServer(ctx, &w)
		a.watchSites(ctx)
		a.collect(ctx)
		if start.Minute()%10 == 0 {
			a.measure(ctx)
		}
		if start.Hour() == 3 && start.Minute() == 30 {
			a.tidy(ctx)
		}
		time.Sleep(max(time.Second, time.Until(start.Add(time.Minute))))
	}
}

func (a *app) watchServer(ctx context.Context, w *watch) {
	var s spec.Status
	if err := a.call(ctx, "server.status", struct{}{}, &s); err != nil {
		log.Printf("monitoring: %v", err)
		return
	}
	cpu := 0.0
	var in, out uint64
	if !w.at.IsZero() && s.CPUAll > w.last.CPUAll {
		cpu = float64(s.CPUBusy-w.last.CPUBusy) / float64(s.CPUAll-w.last.CPUAll) * 100
		secs := time.Since(w.at).Seconds()
		if s.NetIn >= w.last.NetIn && s.NetOut >= w.last.NetOut {
			in, out = uint64(float64(s.NetIn-w.last.NetIn)/secs), uint64(float64(s.NetOut-w.last.NetOut)/secs)
		}
	}
	first := w.at.IsZero()
	w.last, w.at = s, time.Now()
	if first {
		return
	}
	mem, disk := pct(s.MemUsed, s.MemTotal), pct(s.DiskUsed, s.DiskTotal)
	if _, err := a.db.Exec(ctx, `insert into server_minutes values(date_trunc('minute',now()),$1,$2,$3,$4,$5,$6) on conflict do nothing`, cpu, s.Load, mem, disk, int64(in), int64(out)); err != nil {
		log.Printf("monitoring: %v", err)
	}
	to := a.keepers(ctx, 0, "monitoring")
	check := func(key string, bad bool, minutes int, level, body, ok string) {
		if !bad {
			w.high[key] = 0
			a.clear(ctx, key, ok, "/monitoring", to)
			return
		}
		if w.high[key]++; w.high[key] >= minutes {
			a.alert(ctx, key, level, body, "/monitoring", to)
		}
	}
	check("cpu", cpu > 90, 10, "warn", fmt.Sprintf("The processor has been over 90%% busy for 10 minutes (now %.0f%%).", cpu), "The processor load is normal again.")
	check("mem", mem > 92, 10, "warn", fmt.Sprintf("Memory has been over 92%% full for 10 minutes (now %.0f%%).", mem), "Memory use is normal again.")
	check("disk", disk > 85, 1, "warn", fmt.Sprintf("The disk is %.0f%% full.", disk), "The disk has enough free space again.")
	check("diskfull", disk > 95, 1, "bad", fmt.Sprintf("The disk is %.0f%% full. Websites, databases and email stop when it is full.", disk), "The disk is under 95% again.")
	for _, x := range s.Services {
		check("service:"+x.Name, !x.Active, 2, "bad", x.Name+" is not running.", x.Name+" is running again.")
	}
}

func pct(a, b uint64) float64 {
	if b == 0 {
		return 0
	}
	return float64(a) / float64(b) * 100
}

// watchSites opens the first page of every website that should be online.
func (a *app) watchSites(ctx context.Context) {
	ss, err := rows[site](ctx, a.db, siteQ+`where s.paused_by='' and not is_off(u.id)`)
	if err != nil {
		log.Printf("monitoring: %v", err)
		return
	}
	var wg sync.WaitGroup
	slots := make(chan bool, 20)
	for _, s := range ss {
		wg.Go(func() {
			slots <- true
			defer func() { <-slots }()
			code, took := probe(ctx, s)
			ok := works(code)
			fail := 0
			if !ok {
				fail = 1
			}
			a.db.Exec(ctx, `insert into site_hours(site_id,hour,checks,fails,check_ms) values($1,date_trunc('hour',now()),1,$2,$3) on conflict (site_id,hour) do update set checks=site_hours.checks+1,fails=site_hours.fails+$2,check_ms=site_hours.check_ms+$3`, s.ID, fail, took.Milliseconds())
			key, link := fmt.Sprintf("site:%d", s.ID), fmt.Sprintf("/accounts/%d", s.UserID)
			to := append(a.keepers(ctx, s.UserID, "monitoring"), a.owners(ctx, s.UserID)...)
			if ok {
				if s.Fails > 0 || s.DownSince != nil {
					a.db.Exec(ctx, `update sites set fails=0,down_since=null where id=$1`, s.ID)
					a.clear(ctx, key, s.Domain+" is working again.", link, to)
				}
				return
			}
			var n int
			a.db.QueryRow(ctx, `update sites set fails=fails+1,down_since=case when fails>=2 then coalesce(down_since,now()) end where id=$1 returning fails`, s.ID).Scan(&n)
			if n >= 3 {
				why := "it does not answer"
				if code > 0 {
					why = fmt.Sprintf("it answers with error %d", code)
				}
				a.alert(ctx, key, "bad", fmt.Sprintf("%s is down: %s.", s.Domain, why), link, to)
			}
		})
	}
	wg.Wait()
}

/* ---- storage ---- */

// quotaOn says whether the file system itself stops an account at its limit.
func quotaOn() bool { _, err := os.Stat("/etc/panel/quota-on"); return err == nil }

type usedRow struct {
	ID       int64
	Username string
	DiskMB   int64 `db:"disk_mb"`
	MailMB   int64 `db:"mail_mb"`
	DBUsed   int64 `db:"db_used"`
	DiskFull bool
}

// measureSoon looks at the storage again after a change, without waiting for
// the next round.
func (a *app) measureSoon() { go a.measure(context.Background()) }

func (a *app) measure(ctx context.Context) {
	a.measuring.Lock()
	defer a.measuring.Unlock()
	us, err := rows[usedRow](ctx, a.db, `select u.id,u.username,p.disk_mb,p.mail_mb,u.db_used,u.disk_full from users u join plans p on p.id=u.plan_id where u.role='customer'`)
	ds, err2 := rows[struct {
		UserID int64
		Domain string
	}](ctx, a.db, `select user_id,domain from mail_domains`)
	if err != nil || err2 != nil {
		log.Printf("storage: %v %v", err, err2)
		return
	}
	in := map[string][]string{"users": {}, "domains": {}}
	for _, u := range us {
		in["users"] = append(in["users"], u.Username)
	}
	for _, d := range ds {
		in["domains"] = append(in["domains"], d.Domain)
	}
	var out struct{ Users, Domains, Databases map[string]int64 }
	if err := a.call(ctx, "usage", in, &out); err != nil {
		log.Printf("storage: %v", err)
		return
	}
	mail := map[int64]int64{}
	for _, d := range ds {
		mail[d.UserID] += out.Domains[d.Domain]
	}
	for _, u := range us {
		dbs := out.Databases[u.Username]
		disk := out.Users[u.Username] + dbs
		was := u.DiskFull
		if err := a.saveUsed(ctx, &u, disk, mail[u.ID], dbs); err != nil {
			log.Printf("storage of %s: %v", u.Username, err)
			continue // the next round tries again
		}
		if was != u.DiskFull && !quotaOn() {
			a.applySites(ctx, u.ID)
		}
		for _, x := range []struct {
			what, tab   string
			used, limit int64
		}{{"storage", "websites", disk, u.DiskMB << 20}, {"email storage", "email", mail[u.ID], u.MailMB << 20}} {
			if x.limit <= 0 || x.used < x.limit*80/100 {
				continue
			}
			key, level, body := "80", "warn", fmt.Sprintf("%s has used %d%% of its %s.", u.Username, x.used*100/x.limit, x.what)
			if x.used >= x.limit*99/100 {
				key, level = "100", "bad"
				body = fmt.Sprintf("%s has used all of its %s. Websites stay online, but new files and new data are refused until there is space.", u.Username, x.what)
				if x.tab == "email" {
					body = fmt.Sprintf("%s has used all of its %s. Full mailboxes refuse new email until there is space.", u.Username, x.what)
				}
			}
			a.notify(ctx, append(a.keepers(ctx, u.ID, "accounts"), a.owners(ctx, u.ID)...), fmt.Sprintf("%s%s:%d:%s", x.tab, key, u.ID, time.Now().Format("2006-01")), level, body, fmt.Sprintf("/accounts/%d/%s", u.ID, x.tab), true)
		}
	}
}

// saveUsed keeps what was measured, and tells the server when that changes
// what the account may still store.
func (a *app) saveUsed(ctx context.Context, u *usedRow, disk, mail, dbs int64) error {
	a.storing.Lock()
	defer a.storing.Unlock()
	// measuring takes a while, and the package may have changed meanwhile
	if err := a.db.QueryRow(ctx, `select p.disk_mb,u.db_used,u.disk_full from users u join plans p on p.id=u.plan_id where u.id=$1`, u.ID).Scan(&u.DiskMB, &u.DBUsed, &u.DiskFull); err != nil {
		return err
	}
	full := u.DiskMB > 0 && disk >= u.DiskMB<<20*map[bool]int64{true: 97, false: 100}[u.DiskFull]/100
	if full != u.DiskFull || dbs>>20 != u.DBUsed>>20 {
		if err := a.call(ctx, "account.storage", spec.Storage{Username: u.Username, LimitMB: int(u.DiskMB), DatabasesMB: int(dbs >> 20), Full: full}, nil); err != nil {
			return err
		}
	}
	_, err := a.db.Exec(ctx, `update users set disk_used=$2,mail_used=$3,disk_full=$4,db_used=$5 where id=$1`, u.ID, disk, mail, full, dbs)
	u.DiskFull = full
	return err
}

/* ---- visits ---- */

type hit struct {
	Site           int64
	At, MS, Bytes  int64
	Status         int
	Cached         bool
	IP, Path       string
	Referer, Agent string
}

var (
	reBot    = regexp.MustCompile(`(?i)bot|crawl|spider|slurp|monitor|curl|wget|python|scan|HostingPanel|^$|^-$`)
	reStatic = regexp.MustCompile(`(?i)\.(css|js|mjs|map|png|jpe?g|gif|webp|avif|svg|ico|woff2?|ttf|mp4|webm|txt|xml|json)$|^/wp-(json|cron|admin)`)
)

type hourKey struct {
	site int64
	hour time.Time
}
type hourSum struct{ hits, visitors, slow, cached, s4, s5, bytes, ms int64 }
type topKey struct {
	site            int64
	day, kind, name string
}
type topSum struct{ hits, ms int64 }

func (a *app) collect(ctx context.Context) {
	for range 20 {
		var out struct {
			Hits []hit
			More bool
		}
		if err := a.call(ctx, "stats.collect", struct{}{}, &out); err != nil {
			log.Printf("statistics: %v", err)
			return
		}
		if len(out.Hits) > 0 {
			if err := a.count(ctx, out.Hits); err != nil {
				log.Printf("statistics: %v", err)
			}
		}
		if !out.More {
			return
		}
	}
}

// salt changes every day and is then forgotten, so a visitor cannot be
// recognised the next day and no address is stored.
func (a *app) salt(ctx context.Context, day string) string {
	k := "salt:" + day
	s := a.setting(ctx, k)
	if s == "" {
		s = randToken(24)
		a.set(ctx, k, s)
	}
	return s
}

func (a *app) count(ctx context.Context, hits []hit) error {
	ids, err := rows[struct {
		ID     int64
		Domain string
	}](ctx, a.db, `select id,domain from sites`)
	if err != nil {
		return err
	}
	domain := map[int64]string{}
	for _, s := range ids {
		domain[s.ID] = s.Domain
	}
	hours, tops, salts := map[hourKey]*hourSum{}, map[topKey]*topSum{}, map[string]string{}
	return pgx.BeginFunc(ctx, a.db, func(tx pgx.Tx) error {
		for _, h := range hits {
			d, ok := domain[h.Site]
			if !ok {
				continue
			}
			at := time.Unix(h.At, 0)
			day := at.Format("2006-01-02")
			hk := hourKey{h.Site, at.Truncate(time.Hour)}
			s := hours[hk]
			if s == nil {
				s = &hourSum{}
				hours[hk] = s
			}
			s.hits++
			s.bytes += h.Bytes
			s.ms += h.MS
			if h.MS > 1000 {
				s.slow++
			}
			if h.Cached {
				s.cached++
			}
			top := func(kind, name string) {
				k := topKey{h.Site, day, kind, name}
				if tops[k] == nil {
					tops[k] = &topSum{}
				}
				tops[k].hits++
				tops[k].ms += h.MS
			}
			switch {
			case h.Status >= 500:
				s.s5++
				top("error", fmt.Sprint(h.Status, " ", h.Path))
			case h.Status >= 400:
				s.s4++
				top("error", fmt.Sprint(h.Status, " ", h.Path))
			case !reBot.MatchString(h.Agent) && !reStatic.MatchString(h.Path):
				top("page", h.Path)
				if r := strings.TrimPrefix(h.Referer, "www."); r != "" && r != d {
					top("from", r)
				}
				if salts[day] == "" {
					salts[day] = a.salt(ctx, day)
				}
				x := sha256.Sum256([]byte(fmt.Sprint(salts[day], h.Site, h.IP, h.Agent)))
				t, err := tx.Exec(ctx, `insert into site_visitors values($1,$2,$3) on conflict do nothing`, h.Site, day, x[:16])
				if err != nil {
					return err
				}
				s.visitors += t.RowsAffected()
			}
		}
		for k, s := range hours {
			if _, err := tx.Exec(ctx, `insert into site_hours(site_id,hour,hits,visitors,bytes,ms,slow,cached,s4,s5) values($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) on conflict (site_id,hour) do update set
			 hits=site_hours.hits+$3,visitors=site_hours.visitors+$4,bytes=site_hours.bytes+$5,ms=site_hours.ms+$6,slow=site_hours.slow+$7,cached=site_hours.cached+$8,s4=site_hours.s4+$9,s5=site_hours.s5+$10`,
				k.site, k.hour, s.hits, s.visitors, s.bytes, s.ms, s.slow, s.cached, s.s4, s.s5); err != nil {
				return err
			}
		}
		// a scan of thousands of made-up addresses must not fill the database
		ks := make([]topKey, 0, len(tops))
		for k := range tops {
			ks = append(ks, k)
		}
		sort.Slice(ks, func(i, j int) bool { return tops[ks[i]].hits > tops[ks[j]].hits })
		if len(ks) > 3000 {
			ks = ks[:3000]
		}
		for _, k := range ks {
			if _, err := tx.Exec(ctx, `insert into site_tops values($1,$2,$3,$4,$5,$6) on conflict (site_id,day,kind,name) do update set hits=site_tops.hits+$5,ms=site_tops.ms+$6`, k.site, k.day, k.kind, k.name, tops[k].hits, tops[k].ms); err != nil {
				return err
			}
		}
		return nil
	})
}

func (a *app) tidy(ctx context.Context) {
	for _, q := range []string{
		`delete from server_minutes where at<now()-interval '30 days'`,
		`delete from site_hours where hour<now()-interval '400 days'`,
		`delete from site_tops where day<current_date-90 or day<current_date-2 and hits<3`,
		`delete from site_visitors where day<current_date-1`,
		`delete from settings where key like 'salt:%' and key<'salt:'||(current_date-1)::text`,
		`delete from mail_sent where hour<now()-interval '60 days'`,
		`delete from alerts where ended_at<now()-interval '180 days'`,
		`delete from notifications where read_at<now()-interval '180 days'`,
		`delete from updates where at<now()-interval '1 year'`,
	} {
		if _, err := a.db.Exec(ctx, q); err != nil {
			log.Printf("tidying: %v", err)
		}
	}
}

/* ---- API ---- */

var ranges = map[string]struct{ span, step string }{
	"hour": {"1 hour", "1 minute"}, "day": {"24 hours", "10 minutes"}, "week": {"7 days", "1 hour"}, "month": {"30 days", "6 hours"}}

type serverPoint struct {
	At     time.Time `json:"at"`
	CPU    float32   `json:"cpu" db:"cpu"`
	Load   float32   `json:"load"`
	Mem    float32   `json:"mem"`
	Disk   float32   `json:"disk"`
	NetIn  int64     `json:"net_in"`
	NetOut int64     `json:"net_out"`
}

type siteHealth struct {
	ID        int64      `json:"id"`
	UserID    int64      `json:"user_id"`
	Username  string     `json:"username"`
	Domain    string     `json:"domain"`
	Kind      string     `json:"kind"`
	Off       bool       `json:"off"`
	DownSince *time.Time `json:"down_since"`
	Uptime    *float32   `json:"uptime"`
	CheckMS   *int       `json:"check_ms" db:"check_ms"`
	Hits      int        `json:"hits"`
	Errors    int        `json:"errors"`
}

type alertRow struct {
	Body    string     `json:"body"`
	Level   string     `json:"level"`
	Link    string     `json:"link"`
	At      time.Time  `json:"at"`
	EndedAt *time.Time `json:"ended_at"`
}

func (a *app) monitoring(r *req) (any, error) {
	ctx := r.Context()
	id, as := r.me.see()
	out := map[string]any{}
	var err error
	if out["sites"], err = rows[siteHealth](ctx, a.db, `select s.id,s.user_id,u.username,s.domain,s.kind,s.paused_by<>'' or is_off(u.id) as off,s.down_since,h.uptime,h.check_ms,coalesce(h.hits,0)::int as hits,coalesce(h.errors,0)::int as errors
	 from sites s join users u on u.id=s.user_id left join (select site_id,(100-100.0*sum(fails)/nullif(sum(checks),0))::real as uptime,(sum(check_ms)/nullif(sum(checks),0))::int as check_ms,sum(hits) as hits,sum(s5) as errors
	  from site_hours where hour>now()-interval '24 hours' group by site_id) h on h.site_id=s.id
	 where $2='admin' or u.id in (select below($1)) order by s.down_since is null,s.domain`, id, as); err != nil {
		return nil, err
	}
	if as != "admin" {
		return out, nil
	}
	g, ok := ranges[r.URL.Query().Get("range")]
	if !ok {
		g = ranges["day"]
	}
	if out["points"], err = rows[serverPoint](ctx, a.db, `select date_bin($2::text::interval,at,'2020-01-01') as at,avg(cpu)::real as cpu,avg(load)::real as load,avg(mem)::real as mem,max(disk)::real as disk,avg(net_in)::bigint as net_in,avg(net_out)::bigint as net_out
	 from server_minutes where at>now()-$1::text::interval group by 1 order by 1`, g.span, g.step); err != nil {
		return nil, err
	}
	if out["alerts"], err = rows[alertRow](ctx, a.db, `select body,level,link,at,ended_at from alerts order by ended_at is not null,at desc limit 50`); err != nil {
		return nil, err
	}
	var s spec.Status
	if e := a.call(ctx, "server.status", struct{}{}, &s); e == nil {
		out["server"] = s
	}
	return out, nil
}

type hourPoint struct {
	At       time.Time `json:"at"`
	Hits     int64     `json:"hits"`
	Visitors int64     `json:"visitors"`
	Bytes    int64     `json:"bytes"`
	MS       *int64    `json:"ms" db:"ms"`
	Errors   int64     `json:"errors"`
	Checks   int64     `json:"checks"`
	Fails    int64     `json:"fails"`
}

type topRow struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
	Hits int64  `json:"hits"`
	MS   int64  `json:"ms" db:"ms"`
}

func (a *app) siteStats(r *req) (any, error) {
	s, err := a.site(r, false)
	if err != nil {
		return nil, err
	}
	ctx := r.Context()
	days := map[string]int{"day": 1, "week": 7, "month": 30, "year": 365}[r.URL.Query().Get("range")]
	if days == 0 {
		days = 7
	}
	unit := "day"
	if days == 1 {
		unit = "hour"
	}
	out := map[string]any{"unit": unit}
	from := `case when $2::int=1 then now()-interval '24 hours' else current_date-($2::int-1) end`
	if out["points"], err = rows[hourPoint](ctx, a.db, `select date_trunc('`+unit+`',hour) as at,sum(hits) as hits,sum(visitors) as visitors,sum(bytes)::bigint as bytes,(sum(ms)/nullif(sum(hits),0))::bigint as ms,sum(s5) as errors,sum(checks) as checks,sum(fails) as fails
	 from site_hours where site_id=$1 and hour>=`+from+` group by 1 order by 1`, s.ID, days); err != nil {
		return nil, err
	}
	var tot struct {
		Hits, Visitors, Bytes, MS, Slow, Cached, S4, S5, Checks, Fails, CheckMS int64
	}
	if err := a.db.QueryRow(ctx, `select coalesce(sum(hits),0),coalesce(sum(visitors),0),coalesce(sum(bytes),0)::bigint,coalesce(sum(ms)/nullif(sum(hits),0),0)::bigint,coalesce(sum(slow),0),coalesce(sum(cached),0),coalesce(sum(s4),0),coalesce(sum(s5),0),coalesce(sum(checks),0),coalesce(sum(fails),0),coalesce(sum(check_ms)/nullif(sum(checks),0),0)::bigint
	 from site_hours where site_id=$1 and hour>=`+from, s.ID, days).Scan(&tot.Hits, &tot.Visitors, &tot.Bytes, &tot.MS, &tot.Slow, &tot.Cached, &tot.S4, &tot.S5, &tot.Checks, &tot.Fails, &tot.CheckMS); err != nil {
		return nil, err
	}
	out["total"] = map[string]int64{"hits": tot.Hits, "visitors": tot.Visitors, "bytes": tot.Bytes, "ms": tot.MS, "slow": tot.Slow, "cached": tot.Cached, "s4": tot.S4, "s5": tot.S5, "checks": tot.Checks, "fails": tot.Fails, "check_ms": tot.CheckMS}
	ts, err := rows[topRow](ctx, a.db, `select kind,name,hits::bigint,ms::bigint from (select kind,name,sum(hits) as hits,(sum(ms)/greatest(sum(hits),1)) as ms,row_number() over (partition by kind order by sum(hits) desc,name) as n
	  from site_tops where site_id=$1 and day>current_date-$2::int group by 1,2) t where n<=10
	 union all select 'slow',name,hits::bigint,ms::bigint from (select name,sum(hits) as hits,(sum(ms)/greatest(sum(hits),1)) as ms from site_tops where site_id=$1 and kind='page' and day>current_date-$2::int group by 1 having sum(ms)/greatest(sum(hits),1)>300 order by 3 desc limit 10) z
	 order by 1,3 desc`, s.ID, days)
	out["tops"] = ts
	return out, err
}
