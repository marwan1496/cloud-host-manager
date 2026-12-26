// Copyright (C) 2026 Marwan Shokry
// SPDX-License-Identifier: AGPL-3.0-only. Additional terms: see NOTICE

package main

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"hostpanel/internal/spec"
)

/* Who may do what.
   admin     the owner: everything
   staff     works for the host: every customer, only the menus of their role
   reseller, client, customer: everything in their own accounts
   member    invited by a client: the client's accounts, only chosen menus */

type perms map[string]string // menu: "view" or "change"

var staffMenus = []string{"accounts", "websites", "email", "databases", "dns", "plans", "renewals", "monitoring", "updates", "addons", "activity"}
var memberMenus = []string{"websites", "files", "email", "databases", "dns", "jobs", "backups", "statistics", "activity"}

func (p perms) check(menus []string) error {
	n := 0
	for m, v := range p {
		ok := false
		for _, x := range menus {
			ok = ok || x == m
		}
		if !ok || v != "view" && v != "change" {
			return bad("unknown menu %q", m)
		}
		n++
	}
	if n == 0 {
		return bad("choose at least one menu")
	}
	return nil
}

// may says whether a person can see a menu, or change things in it.
func (u user) may(menu string, change bool) bool {
	if menu == "" || u.Role != "staff" && u.Role != "member" {
		return true
	}
	if u.Role == "staff" { // support reaches files and jobs through websites
		switch menu {
		case "files", "jobs", "backups":
			menu, change = "websites", true
		case "statistics":
			menu = "websites"
		}
	}
	v := u.Perms[menu]
	return v == "change" || v == "view" && !change
}

// see is the account whose customers and data a person sees, and "admin" when
// they see the whole server.
func (u user) see() (int64, string) {
	switch {
	case u.Role == "staff":
		return u.ID, "admin"
	case u.Role == "member" && u.ParentID != nil:
		return *u.ParentID, "member"
	}
	return u.ID, u.Role
}

func (u user) wholeServer() bool { return u.Role == "admin" || u.Role == "staff" }

/* ---- people who work for the host ---- */

type role struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	Perms perms  `json:"perms"`
	Used  int    `json:"used"`
}

func (a *app) listTeam(r *req) (any, error) {
	rs, err := rows[role](r.Context(), a.db, `select r.*,(select count(*) from users u where u.role_id=r.id)::int as used from roles r order by name`)
	if err != nil {
		return nil, err
	}
	us, err := rows[user](r.Context(), a.db, "select "+userCols+"where u.role in ('admin','staff') order by u.role,u.username")
	return map[string]any{"roles": rs, "people": us, "menus": staffMenus}, err
}

func (a *app) saveRole(r *req) (any, error) {
	var in role
	if err := r.body(&in); err != nil {
		return nil, err
	}
	in.Name = strings.TrimSpace(in.Name)
	r.detail = in.Name
	if in.Name == "" || len(in.Name) > 60 {
		return nil, bad("give the role a name")
	}
	if err := in.Perms.check(staffMenus); err != nil {
		return nil, err
	}
	var err error
	if in.ID == 0 {
		_, err = a.db.Exec(r.Context(), `insert into roles(name,perms) values($1,$2)`, in.Name, in.Perms)
	} else {
		_, err = a.db.Exec(r.Context(), `update roles set name=$1,perms=$2 where id=$3`, in.Name, in.Perms, in.ID)
	}
	return nil, err
}

func (a *app) deleteRole(r *req) (any, error) {
	t, err := a.db.Exec(r.Context(), `delete from roles where id=$1 and not exists(select 1 from users where role_id=$1)`, r.id("role"))
	if err == nil && t.RowsAffected() == 0 {
		err = bad("someone still has this role; give them another one first")
	}
	return nil, err
}

type personInput struct {
	Username string `json:"username"`
	Password string `json:"password"`
	Name     string `json:"name"`
	Email    string `json:"email"`
	RoleID   *int64 `json:"role_id"`
	Perms    perms  `json:"perms"`
}

func (p *personInput) check(isNew bool) error {
	p.Username = strings.ToLower(strings.TrimSpace(p.Username))
	p.Name, p.Email = strings.TrimSpace(p.Name), strings.TrimSpace(p.Email)
	if isNew && !spec.Username(p.Username) {
		return bad("the username must be 3 to 16 letters or numbers and start with a letter")
	}
	if !spec.Email(p.Email) || len(p.Name) > 100 {
		return bad("enter a valid email address")
	}
	if isNew || p.Password != "" {
		return goodPassword(p.Password)
	}
	return nil
}

// savePerson adds or changes someone who works for the host.
func (a *app) savePerson(r *req) (any, error) {
	var in personInput
	if err := r.body(&in); err != nil {
		return nil, err
	}
	id := r.id("person")
	if err := in.check(id == 0); err != nil {
		return nil, err
	}
	r.detail = in.Username
	if in.RoleID == nil {
		return nil, bad("choose a role")
	}
	if id == 0 {
		_, err := a.db.Exec(r.Context(), `insert into users(username,email,name,pw_hash,role,role_id) values($1,$2,$3,$4,'staff',$5)`, in.Username, in.Email, in.Name, hashPassword(in.Password), in.RoleID)
		return nil, err
	}
	t, err := a.db.Exec(r.Context(), `update users set email=$1,name=$2,role_id=$3 where id=$4 and role='staff'`, in.Email, in.Name, in.RoleID, id)
	if err != nil {
		return nil, err
	}
	if t.RowsAffected() == 0 {
		return nil, errDenied
	}
	return nil, a.personPassword(r.Context(), id, in.Password)
}

func (a *app) personPassword(ctx context.Context, id int64, pw string) error {
	if pw == "" {
		return nil
	}
	if _, err := a.db.Exec(ctx, `update users set pw_hash=$1,totp_on=false,totp_secret='' where id=$2`, hashPassword(pw), id); err != nil {
		return err
	}
	_, err := a.db.Exec(ctx, `delete from sessions where user_id=$1`, id)
	return err
}

func (a *app) deletePerson(r *req) (any, error) {
	err := a.db.QueryRow(r.Context(), `delete from users where id=$1 and role='staff' returning username`, r.id("person")).Scan(&r.detail)
	return nil, err
}

/* ---- a client's own team ---- */

// teamOf returns the account a team belongs to. Team members cannot manage it.
func (a *app) teamOf(r *req) (user, error) {
	u, err := a.open(r, r.id("id"))
	if err != nil {
		return u, err
	}
	if r.me.Role == "member" || r.me.Role == "staff" && !r.me.may("accounts", r.Method != "GET") {
		return u, userErr{403, "only the account's owner can manage its team"}
	}
	if u.Role != "customer" && u.Role != "client" {
		return u, bad("this login has no team")
	}
	return u, nil
}

func (a *app) listMembers(r *req) (any, error) {
	u, err := a.teamOf(r)
	if err != nil {
		return nil, err
	}
	us, err := rows[user](r.Context(), a.db, "select "+userCols+"where u.role='member' and u.parent_id=$1 order by u.username", u.ID)
	return map[string]any{"people": us, "menus": memberMenus}, err
}

func (a *app) saveMember(r *req) (any, error) {
	u, err := a.teamOf(r)
	if err != nil {
		return nil, err
	}
	var in personInput
	if err := r.body(&in); err != nil {
		return nil, err
	}
	id := r.id("member")
	if err := in.check(id == 0); err != nil {
		return nil, err
	}
	if err := in.Perms.check(memberMenus); err != nil {
		return nil, err
	}
	r.detail = fmt.Sprintf("%s for %s", in.Username, u.Username)
	if id == 0 {
		var n int
		if err := a.db.QueryRow(r.Context(), `select count(*) from users where parent_id=$1 and role='member'`, u.ID).Scan(&n); err != nil {
			return nil, err
		}
		if n >= 50 {
			return nil, bad("a team can have at most 50 people")
		}
		_, err := a.db.Exec(r.Context(), `insert into users(username,email,name,pw_hash,role,parent_id,perms) values($1,$2,$3,$4,'member',$5,$6)`, in.Username, in.Email, in.Name, hashPassword(in.Password), u.ID, in.Perms)
		return nil, err
	}
	t, err := a.db.Exec(r.Context(), `update users set email=$1,name=$2,perms=$3 where id=$4 and role='member' and parent_id=$5`, in.Email, in.Name, in.Perms, id, u.ID)
	if err != nil {
		return nil, err
	}
	if t.RowsAffected() == 0 {
		return nil, errDenied
	}
	return nil, a.personPassword(r.Context(), id, in.Password)
}

func (a *app) deleteMember(r *req) (any, error) {
	u, err := a.teamOf(r)
	if err != nil {
		return nil, err
	}
	err = a.db.QueryRow(r.Context(), `delete from users where id=$1 and role='member' and parent_id=$2 returning username`, r.id("member"), u.ID).Scan(&r.detail)
	return nil, err
}

/* ---- settings ---- */

func (a *app) setting(ctx context.Context, key string) string {
	var v string
	a.db.QueryRow(ctx, `select value from settings where key=$1`, key).Scan(&v)
	return v
}

func (a *app) number(ctx context.Context, key string, def int) int {
	if n, err := strconv.Atoi(a.setting(ctx, key)); err == nil {
		return n
	}
	return def
}

type serverSettings struct {
	N8NForClients    bool `json:"n8n_for_clients"`
	ResellerMailHour int  `json:"reseller_mail_hour"`
	ResellerMailDay  int  `json:"reseller_mail_day"`
}

func (a *app) getSettings(r *req) (any, error) {
	ctx := r.Context()
	return serverSettings{a.setting(ctx, "n8n_for_clients") == "1", a.number(ctx, "reseller_mail_hour", 500), a.number(ctx, "reseller_mail_day", 5000)}, nil
}

func (a *app) saveSettings(r *req) (any, error) {
	var in serverSettings
	if err := r.body(&in); err != nil {
		return nil, err
	}
	if min(in.ResellerMailHour, in.ResellerMailDay) < 0 || max(in.ResellerMailHour, in.ResellerMailDay) > 1000000 {
		return nil, bad("check the limits")
	}
	on := "0"
	if in.N8NForClients {
		on = "1"
	}
	for k, v := range map[string]string{"n8n_for_clients": on, "reseller_mail_hour": strconv.Itoa(in.ResellerMailHour), "reseller_mail_day": strconv.Itoa(in.ResellerMailDay)} {
		if err := a.set(r.Context(), k, v); err != nil {
			return nil, err
		}
	}
	return nil, nil
}

func (a *app) set(ctx context.Context, key, value string) error {
	_, err := a.db.Exec(ctx, `insert into settings values($1,$2) on conflict (key) do update set value=$2`, key, value)
	return err
}
