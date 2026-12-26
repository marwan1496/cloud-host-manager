// Copyright (C) 2026 Marwan Shokry
// SPDX-License-Identifier: AGPL-3.0-only. Additional terms: see NOTICE

package main

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"hostpanel/internal/spec"
)

type siteGit struct {
	SiteID      int64      `json:"-"`
	URL         string     `json:"url" db:"url"`
	Branch      string     `json:"branch"`
	Folder      string     `json:"folder"`
	Command     string     `json:"command"`
	NodeCommand string     `json:"node_command"`
	Auto        bool       `json:"auto"`
	Hook        string     `json:"hook"`
	Seen        string     `json:"-"` // the newest commit that was tried
	CheckedAt   *time.Time `json:"checked_at"`
	Error       string     `json:"error"`
}

type deploy struct {
	ID      int64     `json:"id"`
	SiteID  int64     `json:"-"`
	At      time.Time `json:"at"`
	Who     string    `json:"who"`
	Commit  string    `json:"commit"`
	Author  string    `json:"author"`
	Message string    `json:"message"`
	Running bool      `json:"running"`
	OK      bool      `json:"ok" db:"ok"`
	MS      int64     `json:"ms" db:"ms"`
	Output  string    `json:"output"`
}

func (g siteGit) spec(s site) spec.Git {
	return spec.Git{Site: s.spec(), URL: g.URL, Branch: g.Branch, Folder: g.Folder, Command: g.Command, NodeCmd: g.NodeCommand}
}

func (a *app) gitOf(ctx context.Context, id int64) (siteGit, error) {
	return row[siteGit](ctx, a.db, `select * from site_git where site_id=$1`, id)
}

// calm refuses to replace a website's files while a deploy writes them.
func (a *app) calm(ctx context.Context, sites ...int64) error {
	var busy bool
	if err := a.db.QueryRow(ctx, `select exists(select 1 from deploys where running and site_id=any($1))`, sites).Scan(&busy); err != nil {
		return err
	}
	if busy {
		return bad("a deploy is running; try again when it has finished")
	}
	return nil
}

func (a *app) showGit(r *req) (any, error) {
	s, err := a.site(r, true)
	if err != nil {
		return nil, err
	}
	var k struct{ Key string }
	if err := a.call(r.Context(), "git.key", s.spec(), &k); err != nil {
		return nil, err
	}
	ds, err := rows[deploy](r.Context(), a.db, `select * from deploys where site_id=$1 order by id desc limit 20`, s.ID)
	out := map[string]any{"key": k.Key, "deploys": ds, "git": nil}
	if g, e := a.gitOf(r.Context(), s.ID); e == nil {
		g.Hook = "https://" + a.cfg.Host + ":8443/hooks/git/" + g.Hook
		out["git"] = g
	}
	return out, err
}

func (a *app) saveGit(r *req) (any, error) {
	s, err := a.site(r, true)
	if err != nil {
		return nil, err
	}
	if s.Kind == "n8n" {
		return nil, bad("n8n does not come from Git")
	}
	var g siteGit
	if err := r.body(&g); err != nil {
		return nil, err
	}
	g.URL, g.Branch, g.Folder = strings.TrimSpace(g.URL), strings.TrimSpace(g.Branch), strings.Trim(strings.TrimSpace(g.Folder), "/")
	g.Command, g.NodeCommand = strings.TrimSpace(g.Command), strings.TrimSpace(g.NodeCommand)
	r.detail = s.Domain
	in := g.spec(s)
	if err := in.Validate(); err != nil {
		return nil, bad("%s", err)
	}
	var out struct{ Commit, Error string }
	if err := a.call(r.Context(), "git.check", in, &out); err != nil {
		return nil, err
	}
	if out.Error != "" {
		return nil, bad("%s", gitProblem(out.Error, g.URL))
	}
	_, err = a.db.Exec(r.Context(), `insert into site_git(site_id,url,branch,folder,command,node_command,auto,hook,checked_at) values($1,$2,$3,$4,$5,$6,$7,$8,now())
	 on conflict (site_id) do update set url=$2,branch=$3,folder=$4,command=$5,node_command=$6,auto=$7,error='',checked_at=now(),
	 seen=case when site_git.url=$2 and site_git.branch=$3 then site_git.seen else '' end`, s.ID, g.URL, g.Branch, g.Folder, g.Command, g.NodeCommand, g.Auto, randSecret(40))
	return nil, err
}

// gitProblem says what Git's answer means for the person.
func gitProblem(msg, url string) string {
	l := strings.ToLower(msg)
	switch {
	case strings.Contains(l, "has no branch"):
		return msg
	case strings.HasPrefix(url, "https://") && (strings.Contains(l, "could not read username") || strings.Contains(l, "authentication") || strings.Contains(l, "not found") || strings.Contains(l, "askpass")):
		return "this repository does not exist or it is private. For a private one, add the key below to it and use its SSH address, such as git@github.com:name/project.git"
	case strings.Contains(l, "permission denied") || strings.Contains(l, "could not read from remote") && !strings.Contains(l, "resolve"):
		return "the repository did not let this server in. Add the key below to it as a deploy key. Git said: " + msg
	}
	return "Git could not reach the repository: " + msg
}

func (a *app) removeGit(r *req) (any, error) {
	s, err := a.site(r, true)
	if err != nil {
		return nil, err
	}
	_, err = a.db.Exec(r.Context(), `delete from site_git where site_id=$1`, s.ID)
	return nil, err
}

// deployNow brings the newest commit, or an earlier one that worked here.
func (a *app) deployNow(r *req) (any, error) {
	s, err := a.site(r, true)
	if err != nil {
		return nil, err
	}
	var in struct{ ID int64 }
	if err := r.body(&in); err != nil {
		return nil, err
	}
	g, err := a.gitOf(r.Context(), s.ID)
	if err != nil {
		return nil, bad("connect a repository first")
	}
	commit := ""
	if in.ID != 0 {
		if err := a.db.QueryRow(r.Context(), `select commit from deploys where id=$1 and site_id=$2 and commit<>''`, in.ID, s.ID).Scan(&commit); err != nil {
			return nil, errDenied
		}
		r.detail = s.Domain + " " + commit[:8]
	}
	if s.DiskFull {
		return nil, bad("the storage of the package is full")
	}
	return nil, a.startDeploy(context.WithoutCancel(r.Context()), s, g, commit, r.me.Username)
}

func (a *app) startDeploy(ctx context.Context, s site, g siteGit, commit, who string) error {
	var id int64
	if err := a.db.QueryRow(ctx, `insert into deploys(site_id,who) values($1,$2) on conflict do nothing returning id`, s.ID, who).Scan(&id); err != nil {
		return bad("a deploy is running already")
	}
	go a.runDeploy(ctx, id, s, g, commit, who)
	return nil
}

func (a *app) runDeploy(ctx context.Context, id int64, s site, g siteGit, commit, who string) {
	a.deploySlots <- true
	defer func() { <-a.deploySlots }()
	start := time.Now()
	var d struct {
		Commit, Author, Message, Output string
		OK                              bool
	}
	err := func() error {
		in := g.spec(s)
		in.Commit = commit
		if in.NodeCmd != "" {
			rt, err := a.pick(ctx, "node", "")
			if err != nil {
				return err
			}
			in.Node = rt.Build
		}
		if err := a.call(ctx, "git.deploy", in, &d); err != nil || !d.OK {
			return err
		}
		// the website may have been turned off, or moved to a new version, since
		defer a.siteLock(s.ID)()
		now, err := row[site](ctx, a.db, siteQ+"where s.id=$1", s.ID)
		if err != nil || now.Off {
			return err
		}
		if now.Cache != 0 { // visitors must not see the old pages
			if _, err := a.db.Exec(ctx, `update sites set cache_gen=extract(epoch from now())::int where id=$1`, s.ID); err != nil {
				return err
			}
			if now, err = row[site](ctx, a.db, siteQ+"where s.id=$1", s.ID); err != nil {
				return err
			}
			return a.call(ctx, "site.apply", now.spec(), nil)
		}
		if now.Kind == "node" || now.Kind == "python" {
			return a.call(ctx, "site.restart", now.spec(), nil)
		}
		return nil
	}()
	if err != nil {
		d.OK = false
		d.Output = strings.TrimSpace(d.Output + "\n" + err.Error())
	}
	if _, err := a.db.Exec(ctx, `update deploys set running=false,ok=$2,commit=$3,author=$4,message=$5,output=$6,ms=$7 where id=$1`, id, d.OK, d.Commit, d.Author, d.Message, d.Output, time.Since(start).Milliseconds()); err != nil {
		log.Printf("deploy of %s: %v", s.Domain, err)
	}
	if commit == "" && d.Commit != "" {
		a.db.Exec(ctx, `update site_git set seen=$2 where site_id=$1`, s.ID, d.Commit)
	}
	a.db.Exec(ctx, `delete from deploys where site_id=$1 and not running and id not in (select id from deploys where site_id=$1 order by id desc limit 50)`, s.ID)
	if !d.OK && who == "" {
		a.notify(ctx, a.owners(ctx, s.UserID), fmt.Sprintf("deploy:%d", id), "bad", "The new version of "+s.Domain+" could not be put online from Git", fmt.Sprintf("/accounts/%d", s.UserID), true)
	}
}

/* ---- by itself ---- */

func (a *app) gitLoop(ctx context.Context) {
	a.db.Exec(ctx, `update deploys set running=false,output='it was interrupted' where running`)
	for ; ; time.Sleep(time.Minute) {
		ids, err := rows[struct{ SiteID int64 }](ctx, a.db, `select site_id from site_git where auto and (checked_at is null or checked_at<now()-interval '5 minutes') order by checked_at nulls first`)
		if err != nil {
			log.Printf("git: %v", err)
		}
		for _, x := range ids {
			a.lookGit(ctx, x.SiteID)
		}
	}
}

// lookGit deploys when the branch has a commit that was not tried yet.
func (a *app) lookGit(ctx context.Context, siteID int64) {
	s, err := row[site](ctx, a.db, siteQ+"where s.id=$1", siteID)
	if err != nil {
		return
	}
	g, err := a.gitOf(ctx, siteID)
	if err != nil || !g.Auto || s.Off || s.DiskFull {
		a.db.Exec(ctx, `update site_git set checked_at=now() where site_id=$1`, siteID)
		return
	}
	var out struct{ Commit, Error string }
	if err := a.call(ctx, "git.check", g.spec(s), &out); err != nil {
		out.Error = err.Error()
	}
	msg := ""
	if out.Error != "" {
		msg = gitProblem(out.Error, g.URL)
	}
	a.db.Exec(ctx, `update site_git set checked_at=now(),error=$2 where site_id=$1`, siteID, msg)
	if msg == "" && out.Commit != g.Seen {
		a.startDeploy(ctx, s, g, "", "")
	}
}

// gitHook is called by GitHub, GitLab and others after a push. The address is
// the secret; what they send is not read.
func (a *app) gitHook(w http.ResponseWriter, r *http.Request) {
	var id int64
	if err := a.db.QueryRow(r.Context(), `select site_id from site_git where hook=$1 and auto`, r.PathValue("token")).Scan(&id); err != nil {
		http.Error(w, "not found", 404)
		return
	}
	if _, busy := a.hooks.LoadOrStore(id, true); !busy { // many pushes at once are looked at together
		go func() {
			time.Sleep(2 * time.Second)
			a.hooks.Delete(id)
			ctx := context.Background()
			for range 60 { // a push during a deploy waits for its end
				if a.calm(ctx, id) == nil {
					break
				}
				time.Sleep(15 * time.Second)
			}
			a.lookGit(ctx, id)
		}()
	}
	w.WriteHeader(http.StatusAccepted)
}
