// Copyright (C) 2026 Marwan Shokry
// SPDX-License-Identifier: AGPL-3.0-only. Additional terms: see NOTICE

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"hostpanel/internal/spec"
)

// open returns an account the signed-in person may work in: their own, or one
// below them (admin: every account).
func (a *app) open(r *req, id int64) (user, error) {
	r.target = id
	me, as := r.me.see()
	u, err := row[user](r.Context(), a.db, "select "+userCols+"where u.id=$1 and (u.id=$2 or $3='admin' or u.id in (select below($2)))", id, me, as)
	if err != nil || r.me.Role == "staff" && u.wholeServer() {
		return u, errDenied
	}
	return u, nil
}

// manage is for changes only the account's provider may make, never the
// account itself.
func (a *app) manage(r *req, id int64) (user, error) {
	u, err := a.open(r, id)
	if err == nil && (u.ID == r.me.ID || u.wholeServer() || u.Role == "member") {
		err = userErr{403, "this account cannot be changed here"}
	}
	return u, err
}

// hosting is for work inside a hosting account. It must be active.
func (a *app) hosting(r *req, id int64) (user, error) {
	u, err := a.open(r, id)
	if err != nil {
		return u, err
	}
	if u.Role != "customer" {
		return u, bad("this login has no hosting of its own; open one of its accounts")
	}
	if u.Off {
		return u, bad("this account is deactivated")
	}
	return u, nil
}

type plan struct {
	ID           int64  `json:"id"`
	OwnerID      *int64 `json:"owner_id"`
	Name         string `json:"name"`
	MemMB        int    `json:"mem_mb" db:"mem_mb"`
	CPUPct       int    `json:"cpu_pct" db:"cpu_pct"`
	MaxSites     int    `json:"max_sites"`
	MaxMailboxes int    `json:"max_mailboxes"`
	MaxDatabases int    `json:"max_databases"`
	DiskMB       int    `json:"disk_mb" db:"disk_mb"` // 0 is no limit
	MailMB       int    `json:"mail_mb" db:"mail_mb"`
	Terminal     bool   `json:"terminal"`
	WebConf      bool   `json:"web_conf"`
	MailHour     int    `json:"mail_hour"`
	MailDay      int    `json:"mail_day"`
	DiskMode     string `json:"disk_mode"`
	DiskMBs      int    `json:"disk_mbs" db:"disk_mbs"` // read and write, each
	DiskOps      int    `json:"disk_ops"`               // 0 is no limit
	Used         int    `json:"used"`

	Default bool            `json:"default" db:"-"`
	Speed   *spec.DiskLimit `json:"speed,omitempty" db:"-"` // what the accounts get now
}

const planCols = `p.id,p.owner_id,p.name,p.mem_mb,p.cpu_pct,p.max_sites,p.max_mailboxes,p.max_databases,p.disk_mb,p.mail_mb,p.terminal,p.web_conf,p.mail_hour,p.mail_day,p.disk_mode,p.disk_mbs,p.disk_ops, (select count(*) from users u where u.plan_id=p.id)::int as used from plans p `

func meID(u user) int64   { id, _ := u.see(); return id }
func seeAs(u user) string { _, as := u.see(); return as }

func (a *app) usablePlan(r *req, id int64) (plan, error) {
	p, err := row[plan](r.Context(), a.db, "select "+planCols+"where p.id=$1 and ($2='admin' or p.owner_id=$3)", id, seeAs(r.me), r.me.ID)
	if err != nil {
		return p, bad("choose a package")
	}
	return p, nil
}

func (a *app) listPlans(r *req) (any, error) {
	ps, err := rows[plan](r.Context(), a.db, "select "+planCols+"where $1='admin' or p.owner_id=$2 order by p.mem_mb,p.name", seeAs(r.me), r.me.ID)
	if err != nil {
		return nil, err
	}
	main := int64(a.number(r.Context(), defaultKey(r.me), 0))
	s, speedErr := a.speed(r.Context())
	for i := range ps {
		ps[i].Default = ps[i].ID == main
		if speedErr == nil && s.Limits {
			d := ps[i].disk(s)
			ps[i].Speed = &d
		}
	}
	return ps, nil
}

func (a *app) savePlan(r *req) (any, error) {
	var p plan
	if err := r.body(&p); err != nil {
		return nil, err
	}
	p.Name = strings.TrimSpace(p.Name)
	r.detail = p.Name
	if p.Name == "" || len(p.Name) > 60 {
		return nil, bad("give the plan a name")
	}
	if p.MemMB < 256 || p.MemMB > 1<<20 || p.CPUPct < 10 || p.CPUPct > 12800 || min(p.MaxSites, p.MaxMailboxes, p.MaxDatabases) < 0 || max(p.MaxSites, p.MaxMailboxes, p.MaxDatabases) > 10000 {
		return nil, bad("check the limits: at least 256 MB of memory and 10%% CPU")
	}
	if min(p.DiskMB, p.MailMB, p.MailHour, p.MailDay) < 0 || max(p.DiskMB, p.MailMB) > 1<<30 || max(p.MailHour, p.MailDay) > 1000000 {
		return nil, bad("check the storage and email limits")
	}
	if p.DiskMode == "" {
		p.DiskMode = diskAuto
	}
	if p.DiskMode != diskAuto && p.DiskMode != diskOwn && p.DiskMode != diskNone {
		return nil, bad("choose how to limit the disk speed")
	}
	if p.DiskMode != diskOwn {
		p.DiskMBs, p.DiskOps = 0, 0
	} else if p.DiskMBs < 1 || p.DiskMBs > 100000 || p.DiskOps != 0 && p.DiskOps < 50 || p.DiskOps > 10000000 {
		return nil, bad("check the disk speed: at least 1 MB a second, and 50 operations a second or 0 for no limit")
	}
	if err := a.mailCap(r, p.MailHour, p.MailDay); err != nil {
		return nil, err
	}
	if p.ID == 0 {
		_, err := a.db.Exec(r.Context(), `insert into plans(owner_id,name,mem_mb,cpu_pct,max_sites,max_mailboxes,max_databases,disk_mb,mail_mb,terminal,web_conf,mail_hour,mail_day,disk_mode,disk_mbs,disk_ops) values($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16)`,
			r.me.ID, p.Name, p.MemMB, p.CPUPct, p.MaxSites, p.MaxMailboxes, p.MaxDatabases, p.DiskMB, p.MailMB, p.Terminal, p.WebConf, p.MailHour, p.MailDay, p.DiskMode, p.DiskMBs, p.DiskOps)
		return nil, err
	}
	if _, err := a.usablePlan(r, p.ID); err != nil {
		return nil, errDenied
	}
	if _, err := a.db.Exec(r.Context(), `update plans set name=$1,mem_mb=$2,cpu_pct=$3,max_sites=$4,max_mailboxes=$5,max_databases=$6,disk_mb=$8,mail_mb=$9,terminal=$10,web_conf=$11,mail_hour=$12,mail_day=$13,disk_mode=$14,disk_mbs=$15,disk_ops=$16 where id=$7`,
		p.Name, p.MemMB, p.CPUPct, p.MaxSites, p.MaxMailboxes, p.MaxDatabases, p.ID, p.DiskMB, p.MailMB, p.Terminal, p.WebConf, p.MailHour, p.MailDay, p.DiskMode, p.DiskMBs, p.DiskOps); err != nil {
		return nil, err
	}
	us, err := rows[user](r.Context(), a.db, "select "+userCols+"where u.plan_id=$1", p.ID)
	if err != nil {
		return nil, err
	}
	for _, u := range us {
		if err := a.applyAccount(r.Context(), u); err != nil {
			return nil, err
		}
	}
	a.measureSoon()
	return nil, nil
}

// mailCap keeps resellers under the sending limits the server's owner set.
func (a *app) mailCap(r *req, hour, day int) error {
	if r.me.Role != "reseller" {
		return nil
	}
	h, d := a.number(r.Context(), "reseller_mail_hour", 500), a.number(r.Context(), "reseller_mail_day", 5000)
	if hour > h || day > d {
		return bad("the server allows at most %d emails an hour and %d a day for each account", h, d)
	}
	return nil
}

func (a *app) deletePlan(r *req) (any, error) {
	p, err := a.usablePlan(r, r.id("plan"))
	if err != nil {
		return nil, errDenied
	}
	r.detail = p.Name
	if p.Used > 0 {
		return nil, bad("%d accounts use this plan; move them first", p.Used)
	}
	if _, err = a.db.Exec(r.Context(), `delete from plans where id=$1`, p.ID); err != nil {
		return nil, err
	}
	_, err = a.db.Exec(r.Context(), `delete from settings where key like 'default_plan%' and value=$1`, fmt.Sprint(p.ID))
	return nil, err
}

func (a *app) listAccounts(r *req) (any, error) {
	return rows[user](r.Context(), a.db, "select "+userCols+`where u.role not in ('admin','staff','member') and (u.id=$1 or $2='admin' or u.id in (select below($1))) and (u.id<>$1 or u.role='customer') order by u.username`, meID(r.me), seeAs(r.me))
}

type domainRow struct {
	Domain   string     `json:"domain"`
	UserID   int64      `json:"user_id"`
	Username string     `json:"username"`
	Owner    string     `json:"owner"`
	SiteID   *int64     `json:"site_id"`
	Kind     string     `json:"kind"`
	HTTPS    bool       `json:"https" db:"https"`
	Email    bool       `json:"email"`
	DNS      bool       `json:"dns" db:"dns"`
	Off      bool       `json:"off"`
	RenewsOn *time.Time `json:"renews_on"`
	Note     string     `json:"note"`
}

// listDomains is every domain the person can see, however it is used.
func (a *app) listDomains(r *req) (any, error) {
	return rows[domainRow](r.Context(), a.db, `
	 with d as (select domain,user_id from sites union select domain,user_id from mail_domains union select domain,user_id from zones)
	 select d.domain,d.user_id,u.username,coalesce(o.username,'') as owner,s.id as site_id,coalesce(s.kind,'') as kind,coalesce(s.https,false) as https,
	  exists(select 1 from mail_domains m where m.domain=d.domain and m.user_id=d.user_id) as email,
	  exists(select 1 from zones z where z.domain=d.domain and z.user_id=d.user_id) as dns, is_off(u.id) or coalesce(s.paused_by,'')<>'' as off,x.renews_on,coalesce(x.note,'') as note
	 from d join users u on u.id=d.user_id left join users o on o.id=u.parent_id left join sites s on s.domain=d.domain and s.user_id=d.user_id left join domain_dates x on x.domain=d.domain
	 where $2='admin' or u.id=$1 or u.id in (select below($1)) order by d.domain`, meID(r.me), seeAs(r.me))
}

func (a *app) overview(r *req) (any, error) {
	out := map[string]any{}
	type counts struct {
		Accounts, Off, Sites, Mailboxes, Databases, Due int
	}
	c, err := row[counts](r.Context(), a.db, `
	 with v as (select id,renews_on from users where role='customer' and ($2='admin' or id=$1 or id in (select below($1))))
	 select (select count(*) from v)::int as accounts,(select count(*) from v where is_off(id))::int as off,
	  (select count(*) from sites where user_id in (select id from v))::int as sites,
	  (select count(*) from mailboxes b join mail_domains d on d.id=b.domain_id where d.user_id in (select id from v))::int as mailboxes,
	  (select count(*) from databases where user_id in (select id from v))::int as databases,
	  (select count(*) from v where renews_on<=current_date+30)::int as due`, meID(r.me), seeAs(r.me))
	if err != nil {
		return nil, err
	}
	out["counts"] = map[string]int{"accounts": c.Accounts, "off": c.Off, "sites": c.Sites, "mailboxes": c.Mailboxes, "databases": c.Databases, "due": c.Due}
	if r.me.wholeServer() && r.me.may("monitoring", false) {
		var s spec.Status
		if err := a.call(r.Context(), "server.status", struct{}{}, &s); err == nil {
			out["server"] = s
		}
	}
	return out, nil
}

type accountInput struct {
	Username   *string `json:"username"`
	Password   *string `json:"password"`
	Role       *string `json:"role"`
	Name       *string `json:"name"`
	Email      *string `json:"email"`
	PlanID     *int64  `json:"plan_id"`
	ParentID   *int64  `json:"parent_id"`
	RenewsOn   *string `json:"renews_on"`
	PriceCents *int    `json:"price_cents"`
	Currency   *string `json:"currency"`
	Months     *int    `json:"period_months"`
}

// merge checks the input and puts it on top of u.
func (a *app) merge(r *req, u *user, in accountInput) error {
	if in.Name != nil {
		u.Name = strings.TrimSpace(*in.Name)
	}
	if in.Email != nil {
		u.Email = strings.TrimSpace(*in.Email)
	}
	if !spec.Email(u.Email) || len(u.Name) > 100 {
		return bad("enter a valid email address")
	}
	if u.Role == "customer" {
		if in.PlanID != nil {
			p, err := a.usablePlan(r, *in.PlanID)
			if err != nil {
				return err
			}
			u.PlanID = &p.ID
		}
		if u.PlanID == nil {
			p, err := a.usablePlan(r, int64(a.number(r.Context(), defaultKey(r.me), 0)))
			if err != nil {
				return bad("choose a package")
			}
			u.PlanID = &p.ID
		}
	}
	if in.RenewsOn != nil {
		u.RenewsOn = nil
		if *in.RenewsOn != "" {
			t, err := time.Parse("2006-01-02", *in.RenewsOn)
			if err != nil {
				return bad("the renewal date is not valid")
			}
			u.RenewsOn = &t
		}
	}
	if in.PriceCents != nil {
		u.PriceCents = *in.PriceCents
	}
	if in.Currency != nil {
		u.Currency = strings.ToUpper(*in.Currency)
	}
	if in.Months != nil {
		u.Months = *in.Months
	}
	if u.PriceCents < 0 || u.PriceCents > 1e8 || len(u.Currency) != 3 || strings.Trim(u.Currency, "ABCDEFGHIJKLMNOPQRSTUVWXYZ") != "" || u.Months < 1 || u.Months > 120 {
		return bad("check the price, currency and renewal period")
	}
	if in.ParentID != nil {
		if *in.ParentID == 0 {
			u.ParentID = nil
			if !r.me.wholeServer() {
				u.ParentID = &r.me.ID
			}
		} else {
			p, err := a.open(r, *in.ParentID)
			r.target = u.ID
			ok := err == nil && p.ID != u.ID && (p.Role == "reseller" && u.Role != "reseller" || p.Role == "client" && u.Role == "customer")
			if !ok {
				return bad("this account cannot belong to that login")
			}
			u.ParentID = &p.ID
		}
	}
	return nil
}

func (a *app) createAccount(r *req) (any, error) {
	var in accountInput
	if err := r.body(&in); err != nil {
		return nil, err
	}
	if in.Username == nil || in.Password == nil || in.Role == nil {
		return nil, bad("enter a username, a password and a type")
	}
	u := user{Username: strings.ToLower(*in.Username), Role: *in.Role, Currency: "USD", Months: 12}
	r.detail = u.Username
	if !spec.Username(u.Username) {
		return nil, bad("the username must be 3 to 16 letters or numbers and start with a letter")
	}
	if !(u.Role == "customer" || u.Role == "client" || u.Role == "reseller" && r.me.wholeServer()) {
		return nil, bad("choose an account type")
	}
	if err := goodPassword(*in.Password); err != nil {
		return nil, err
	}
	if in.ParentID == nil {
		zero := int64(0)
		in.ParentID = &zero
	}
	if err := a.merge(r, &u, in); err != nil {
		return nil, err
	}
	var id int64
	err := pgx.BeginFunc(r.Context(), a.db, func(tx pgx.Tx) error {
		if err := tx.QueryRow(r.Context(), `insert into users(username,email,name,pw_hash,role,parent_id,plan_id,renews_on,price_cents,currency,period_months)
		 values($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11) returning id`, u.Username, u.Email, u.Name, hashPassword(*in.Password), u.Role, u.ParentID, u.PlanID, u.RenewsOn, u.PriceCents, u.Currency, u.Months).Scan(&id); err != nil {
			return err
		}
		if u.Role != "customer" {
			return nil
		}
		// the server account is made before the commit, so both exist or neither
		return a.applyAccount(r.Context(), u)
	})
	r.target = id
	return map[string]int64{"id": id}, err
}

// applyAccount makes the Linux account and its limits match the plan.
func (a *app) applyAccount(ctx context.Context, u user) error {
	if u.Role != "customer" || u.PlanID == nil {
		return nil
	}
	p, err := row[plan](ctx, a.db, "select "+planCols+"where p.id=$1", *u.PlanID)
	if err != nil {
		return err
	}
	a.storing.Lock()
	defer a.storing.Unlock()
	// read again under the lock; a new account is not saved yet and has nothing
	a.db.QueryRow(ctx, `select db_used,disk_full from users where username=$1`, u.Username).Scan(&u.DBUsed, &u.DiskFull)
	acc := spec.Account{Username: u.Username, MemMB: p.MemMB, CPUPct: p.CPUPct, Suspended: u.Off,
		Storage: spec.Storage{Username: u.Username, LimitMB: p.DiskMB, DatabasesMB: int(u.DBUsed >> 20), Full: p.DiskMB > 0 && u.DiskFull}}
	if p.DiskMode != diskNone {
		s, err := a.speed(ctx)
		if err != nil {
			return err
		}
		acc.Disk = p.disk(s)
	}
	return a.call(ctx, "account.apply", acc, nil)
}

func (a *app) updateAccount(r *req) (any, error) {
	u, err := a.manage(r, r.id("id"))
	if err != nil {
		return nil, err
	}
	var in accountInput
	if err := r.body(&in); err != nil {
		return nil, err
	}
	r.detail = u.Username
	if in.Username != nil || in.Role != nil || in.Password != nil {
		return nil, bad("the username and type cannot be changed")
	}
	before := u.Off
	if err := a.merge(r, &u, in); err != nil {
		return nil, err
	}
	if _, err := a.db.Exec(r.Context(), `update users set email=$1,name=$2,parent_id=$3,plan_id=$4,renews_on=$5,price_cents=$6,currency=$7,period_months=$8 where id=$9`,
		u.Email, u.Name, u.ParentID, u.PlanID, u.RenewsOn, u.PriceCents, u.Currency, u.Months, u.ID); err != nil {
		return nil, err
	}
	now, err := a.open(r, u.ID)
	if err != nil {
		return nil, err
	}
	if now.Off != before {
		if err := a.applyStatus(r.Context(), u.ID); err != nil {
			return nil, err
		}
	}
	err = a.applyAccount(r.Context(), now)
	a.measureSoon() // a bigger package has room again at once
	return nil, err
}

func (a *app) setStatus(r *req) (any, error) {
	u, err := a.manage(r, r.id("id"))
	if err != nil {
		return nil, err
	}
	var in struct{ Active bool }
	if err := r.body(&in); err != nil {
		return nil, err
	}
	st := "suspended"
	r.detail = u.Username + " deactivated"
	if in.Active {
		st = "active"
		r.detail = u.Username + " activated"
	}
	if _, err := a.db.Exec(r.Context(), `update users set status=$1 where id=$2`, st, u.ID); err != nil {
		return nil, err
	}
	return nil, a.applyStatus(r.Context(), u.ID)
}

// applyStatus starts or stops every site at or below an account, and its email.
func (a *app) applyStatus(ctx context.Context, id int64) error {
	ctx = context.WithoutCancel(ctx)
	if _, err := a.db.Exec(ctx, `delete from sessions where is_off(user_id)`); err != nil {
		return err
	}
	first := a.applySites(ctx, id)
	us, err := rows[user](ctx, a.db, "select "+userCols+"where u.role='customer' and (u.id=$1 or u.id in (select below($1)))", id)
	if err != nil {
		return err
	}
	for _, u := range us { // their own database servers and tools
		if err := a.applyAccount(ctx, u); err != nil && first == nil {
			first = err
		}
	}
	if err := a.syncMail(ctx); err != nil && first == nil {
		first = err
	}
	return first
}

func (a *app) setPassword(r *req) (any, error) {
	u, err := a.manage(r, r.id("id"))
	if err != nil {
		return nil, err
	}
	var in struct {
		Password  string
		ResetTOTP bool `json:"reset_totp"`
	}
	if err := r.body(&in); err != nil {
		return nil, err
	}
	r.detail = u.Username
	if err := goodPassword(in.Password); err != nil {
		return nil, err
	}
	if _, err := a.db.Exec(r.Context(), `update users set pw_hash=$1, totp_on=totp_on and not $3 where id=$2`, hashPassword(in.Password), u.ID, in.ResetTOTP); err != nil {
		return nil, err
	}
	_, err = a.db.Exec(r.Context(), `delete from sessions where user_id=$1`, u.ID)
	return nil, err
}

func (a *app) deleteAccount(r *req) (any, error) {
	u, err := a.manage(r, r.id("id"))
	if err != nil {
		return nil, err
	}
	r.detail = u.Username
	if r.URL.Query().Get("confirm") != u.Username {
		return nil, bad("type the username to confirm")
	}
	var n int
	if err := a.db.QueryRow(r.Context(), `select count(*) from users where parent_id=$1 and role<>'member'`, u.ID).Scan(&n); err != nil {
		return nil, err
	}
	if n > 0 {
		return nil, bad("%d accounts belong to this login; move or delete them first", n)
	}
	if u.Role == "customer" {
		ctx := context.WithoutCancel(r.Context())
		ss, err := rows[site](ctx, a.db, siteQ+`where s.user_id=$1`, u.ID)
		if err != nil {
			return nil, err
		}
		for _, s := range ss {
			if err := a.removeSite(ctx, s); err != nil {
				return nil, err
			}
		}
		dbs, err := rows[database](ctx, a.db, `select * from databases where user_id=$1`, u.ID)
		if err != nil {
			return nil, err
		}
		for _, d := range dbs {
			if err := a.removeDatabase(ctx, u.Username, d); err != nil {
				return nil, err
			}
		}
		zs, err := rows[zone](ctx, a.db, `select id,user_id,domain,serial from zones where user_id=$1`, u.ID)
		if err != nil {
			return nil, err
		}
		for _, z := range zs {
			if err := a.removeZone(ctx, z); err != nil {
				return nil, err
			}
		}
		ms, err := rows[struct{ Domain string }](ctx, a.db, `delete from mail_domains where user_id=$1 returning domain`, u.ID)
		if err != nil {
			return nil, err
		}
		if err := a.syncMail(ctx); err != nil {
			return nil, err
		}
		for _, m := range ms {
			if err := a.forgetMail(ctx, m.Domain, ""); err != nil {
				return nil, err
			}
		}
		if err := a.call(ctx, "account.delete", map[string]string{"username": u.Username}, nil); err != nil {
			return nil, err
		}
	}
	if _, err := a.db.Exec(r.Context(), `delete from users where parent_id=$1 and role='member'`, u.ID); err != nil {
		return nil, err
	}
	_, err = a.db.Exec(r.Context(), `update plans set owner_id=$2 where owner_id=$1`, u.ID, r.me.ID)
	if err != nil {
		return nil, err
	}
	_, err = a.db.Exec(r.Context(), `delete from users where id=$1`, u.ID)
	return nil, err
}

func (a *app) getAccount(r *req) (any, error) {
	u, err := a.open(r, r.id("id"))
	if err != nil {
		return nil, err
	}
	out := map[string]any{"account": u}
	if u.PlanID != nil {
		p, err := row[plan](r.Context(), a.db, "select "+planCols+"where p.id=$1", *u.PlanID)
		if err != nil {
			return nil, err
		}
		if s, err := a.speed(r.Context()); err == nil && s.Limits {
			d := p.disk(s)
			p.Speed = &d
		}
		out["plan"] = p
	}
	may := func(m string) bool { return r.me.may(m, false) }
	out["sites"], out["databases"], out["mail"], out["zones"] = []site{}, []database{}, []mailDomain{}, []zone{}
	if may("websites") || may("files") || may("statistics") || may("jobs") || may("databases") {
		ss, err := rows[site](r.Context(), a.db, siteQ+`where s.user_id=$1 order by s.domain`, u.ID)
		if err != nil {
			return nil, err
		}
		for i := range ss {
			ss[i].Release, ss[i].PrevRelease = release(ss[i].Build), release(ss[i].PrevBuild)
		}
		out["sites"] = ss
	}
	if may("databases") {
		if out["databases"], err = rows[database](r.Context(), a.db, `select * from databases where user_id=$1 order by kind,name`, u.ID); err != nil {
			return nil, err
		}
	}
	if may("email") {
		if out["mail"], err = a.mailOf(r.Context(), u.ID); err != nil {
			return nil, err
		}
		if u.PlanID != nil {
			if out["sending"], err = a.mailStateOf(r.Context(), u.ID); err != nil {
				return nil, err
			}
		}
	}
	if may("dns") {
		out["zones"], err = a.zonesOf(r.Context(), u.ID)
	}
	return out, err
}

/* ---- renewals ---- */

func (a *app) renewAccount(r *req) (any, error) {
	u, err := a.manage(r, r.id("id"))
	if err != nil {
		return nil, err
	}
	r.detail = u.Username
	if u.RenewsOn == nil {
		return nil, bad("set a renewal date first")
	}
	var next time.Time
	if err := a.db.QueryRow(r.Context(), `update users set renews_on=(renews_on+make_interval(months=>period_months))::date where id=$1 returning renews_on`, u.ID).Scan(&next); err != nil {
		return nil, err
	}
	r.detail += " until " + next.Format("2 Jan 2006")
	_, err = a.db.Exec(r.Context(), `update notifications set read_at=now() where about_id=$1 and read_at is null`, u.ID)
	return map[string]string{"renews_on": next.Format("2006-01-02")}, err
}

// renewals checks every hour. Each stage (30, 14, 7, 3 and 1 days before, the
// day itself, and overdue) is sent once for each renewal date.
func (a *app) renewals(ctx context.Context) {
	for ; ; time.Sleep(time.Hour) {
		if err := a.checkRenewals(ctx); err != nil {
			log.Printf("renewals: %v", err)
		}
		if err := a.checkDomains(ctx); err != nil {
			log.Printf("domain renewals: %v", err)
		}
	}
}

func (a *app) checkRenewals(ctx context.Context) error {
	type dueRow struct {
		ID       int64
		Username string
		Days     int
		Due      time.Time
		Price    int
		Currency string
		To       int64
		ToEmail  string
	}
	// the account's reseller is told; without one, every admin is
	due, err := rows[dueRow](ctx, a.db, `
	 select u.id,u.username,(u.renews_on-current_date)::int as days,u.renews_on as due,u.price_cents as price,u.currency,t.id as "to",t.email as to_email
	 from users u left join users p on p.id=u.parent_id left join users pp on pp.id=p.parent_id
	 join users t on t.id=case when p.role='reseller' then p.id when pp.role='reseller' then pp.id end
	   or (coalesce(p.role,'')<>'reseller' and coalesce(pp.role,'')<>'reseller' and t.role='admin')
	 where u.renews_on<=current_date+30 and u.role<>'admin'`)
	if err != nil {
		return err
	}
	for _, d := range due {
		stage := -1
		for _, s := range []int{30, 14, 7, 3, 1, 0} {
			if d.Days >= 0 && d.Days <= s {
				stage = s
			}
		}
		when := "is due today"
		switch {
		case d.Days < 0:
			when = fmt.Sprintf("was due on %s", d.Due.Format("2 Jan 2006"))
		case d.Days == 1:
			when = "is due tomorrow"
		case d.Days > 1:
			when = fmt.Sprintf("is due in %d days, on %s", d.Days, d.Due.Format("2 Jan 2006"))
		}
		body := fmt.Sprintf("%s: renewal %s", d.Username, when)
		if d.Price > 0 {
			body += fmt.Sprintf(" (%d.%02d %s)", d.Price/100, d.Price%100, d.Currency)
		}
		t, err := a.db.Exec(ctx, `insert into notifications(user_id,about_id,due,stage,body) values($1,$2,$3,$4,$5) on conflict do nothing`, d.To, d.ID, d.Due, stage, body)
		if err != nil {
			return err
		}
		if t.RowsAffected() == 1 {
			a.mail(d.ToEmail, body, body+"\r\n\r\nOpen the panel: https://"+a.cfg.Host+":8443/")
		}
	}
	return nil
}

// checkDomains reminds about the renewal date of single domains, with the same
// stages, and tells the customer too.
func (a *app) checkDomains(ctx context.Context) error {
	ds, err := rows[struct {
		Domain   string
		UserID   int64
		Username string
		Days     int
		RenewsOn time.Time
	}](ctx, a.db, `select x.domain,x.user_id,u.username,(x.renews_on-current_date)::int as days,x.renews_on from domain_dates x join users u on u.id=x.user_id where x.renews_on<=current_date+30`)
	for _, d := range ds {
		stage := -1
		for _, s := range []int{30, 14, 7, 3, 1, 0} {
			if d.Days >= 0 && d.Days <= s {
				stage = s
			}
		}
		when, level := fmt.Sprintf("renews in %d days, on %s", d.Days, d.RenewsOn.Format("2 Jan 2006")), "info"
		switch {
		case d.Days < 0:
			when, level = "was due for renewal on "+d.RenewsOn.Format("2 Jan 2006"), "bad"
		case d.Days == 0:
			when, level = "renews today", "warn"
		case d.Days == 1:
			when, level = "renews tomorrow", "warn"
		}
		a.notify(ctx, append(a.keepers(ctx, d.UserID, "renewals"), a.owners(ctx, d.UserID)...), fmt.Sprintf("domain:%s:%s:%d", d.Domain, d.RenewsOn.Format("20060102"), stage), level, fmt.Sprintf("%s (%s) %s.", d.Domain, d.Username, when), "/domains", true)
	}
	return err
}

func (a *app) domainDate(r *req) (any, error) {
	d, err := cleanDomain(r.PathValue("domain"))
	if err != nil {
		return nil, err
	}
	r.detail = d
	var owner int64
	if err := a.db.QueryRow(r.Context(), `select user_id from (select domain,user_id from sites union select domain,user_id from mail_domains union select domain,user_id from zones) x where domain=$1 limit 1`, d).Scan(&owner); err != nil {
		return nil, errDenied
	}
	if _, err := a.open(r, owner); err != nil {
		return nil, err
	}
	var in struct {
		RenewsOn string `json:"renews_on"`
		Note     string `json:"note"`
	}
	if err := r.body(&in); err != nil {
		return nil, err
	}
	if in.RenewsOn == "" {
		_, err := a.db.Exec(r.Context(), `delete from domain_dates where domain=$1`, d)
		return nil, err
	}
	if _, err := time.Parse("2006-01-02", in.RenewsOn); err != nil || len(in.Note) > 200 {
		return nil, bad("the renewal date is not valid")
	}
	_, err = a.db.Exec(r.Context(), `insert into domain_dates values($1,$2,$3,$4) on conflict (domain) do update set user_id=$2,renews_on=$3,note=$4`, d, owner, in.RenewsOn, in.Note)
	if err == nil {
		go a.checkDomains(context.WithoutCancel(r.Context()))
	}
	return nil, err
}

type notification struct {
	ID        int64      `json:"id"`
	AboutID   *int64     `json:"about_id"`
	Level     string     `json:"level"`
	Link      string     `json:"link"`
	Body      string     `json:"body"`
	Stage     int        `json:"stage"`
	CreatedAt time.Time  `json:"created_at"`
	ReadAt    *time.Time `json:"read_at"`
}

func (a *app) listNotifications(r *req) (any, error) {
	return rows[notification](r.Context(), a.db, `select id,about_id,body,stage,level,link,created_at,read_at from notifications where user_id=$1 order by read_at is not null, created_at desc, id desc limit 100`, r.me.ID)
}

func (a *app) readNotifications(r *req) (any, error) {
	_, err := a.db.Exec(r.Context(), `update notifications set read_at=now() where user_id=$1 and read_at is null`, r.me.ID)
	return nil, err
}

type auditRow struct {
	ID     int64     `json:"id"`
	Actor  string    `json:"actor"`
	Action string    `json:"action"`
	Detail string    `json:"detail"`
	Error  string    `json:"error"`
	IP     string    `json:"ip" db:"ip"`
	At     time.Time `json:"at"`
}

func (a *app) activity(r *req) (any, error) {
	return rows[auditRow](r.Context(), a.db, `select id,actor,action,detail,error,ip,at from audit where $2='admin' or actor=$3 or target_id=$1 or target_id in (select below($1)) order by id desc limit 200`, meID(r.me), seeAs(r.me), r.me.Username)
}

/* ---- add-ons ---- */

type addon struct {
	ID           int64  `json:"id"`
	Name         string `json:"name"`
	URL          string `json:"url"`
	ForCustomers bool   `json:"for_customers"`
}

func (a *app) listAddons(r *req) (any, error) {
	ls, err := rows[addon](r.Context(), a.db, `select * from addons where for_customers or $1='admin' order by name`, seeAs(r.me))
	out := map[string]any{"links": ls}
	if r.me.wholeServer() {
		var st []map[string]any
		if e := a.call(r.Context(), "addons.status", struct{}{}, &st); e == nil {
			out["known"] = st
		}
	}
	return out, err
}

func (a *app) addAddon(r *req) (any, error) {
	var in addon
	if err := r.body(&in); err != nil {
		return nil, err
	}
	r.detail = in.Name
	u, err := url.Parse(in.URL)
	if err != nil || u.Scheme != "https" || u.Host == "" || strings.TrimSpace(in.Name) == "" || len(in.Name) > 60 {
		return nil, bad("enter a name and an address that starts with https://")
	}
	_, err = a.db.Exec(r.Context(), `insert into addons(name,url,for_customers) values($1,$2,$3)`, in.Name, u.String(), in.ForCustomers)
	return nil, err
}

func (a *app) deleteAddon(r *req) (any, error) {
	_, err := a.db.Exec(r.Context(), `delete from addons where id=$1`, r.id("addon"))
	return nil, err
}

// integration prints the lists that Imunify360 asks a hosting panel for.
// https://docs.imunify360.com/control_panel_integration/
func (a *app) integration(ctx context.Context, what string) error {
	us, err := rows[user](ctx, a.db, "select "+userCols+"where u.role in ('customer','admin') order by u.id")
	if err != nil {
		return err
	}
	var data any
	switch what {
	case "panel_info":
		data = map[string]string{"name": "hostpanel", "version": "0.1"}
	case "users", "admins":
		l := []map[string]any{}
		for i, u := range us {
			if what == "admins" && u.Role == "admin" {
				l = append(l, map[string]any{"name": u.Username, "unix_user": "root", "email": u.Email, "locale_code": "EN_us", "is_main": i == 0})
			}
			if what == "users" && u.Role == "customer" {
				owner := u.ParentName
				if owner == "" {
					owner = "root"
				}
				l = append(l, map[string]any{"id": u.ID, "username": u.Username, "owner": owner, "email": u.Email, "home": "/srv/panel/" + u.Username, "package": map[string]string{"name": u.PlanName, "owner": owner}})
			}
		}
		data = l
	case "domains":
		ss, err := rows[site](ctx, a.db, siteQ+"order by s.id")
		if err != nil {
			return err
		}
		m := map[string]any{}
		first := map[int64]bool{}
		for _, s := range ss {
			root := fmt.Sprintf("/srv/panel/%s/%d", s.Username, s.ID)
			if s.Kind != "node" && s.Kind != "python" {
				root += "/public"
			}
			m[s.Domain] = map[string]any{"document_root": root, "is_main": !first[s.UserID], "owner": s.Username}
			first[s.UserID] = true
		}
		data = m
	default:
		return fmt.Errorf("unknown list %q", what)
	}
	return json.NewEncoder(os.Stdout).Encode(map[string]any{"data": data, "metadata": map[string]string{"result": "ok"}})
}
