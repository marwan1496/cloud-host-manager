// Copyright (C) 2026 Marwan Shokry
// SPDX-License-Identifier: AGPL-3.0-only. Additional terms: see NOTICE

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"hostpanel/internal/spec"
)

/* Bringing an account over from cPanel: read the file, show what is in it,
   and then make each website, database and mailbox in this account. One thing
   that fails does not stop the others. */

type importLine struct {
	What string `json:"what"` // website, database or mailbox
	Name string `json:"name"`
	OK   bool   `json:"ok"`
	Text string `json:"text"`
}

type anImport struct {
	ID     int64         `json:"id"`
	UserID int64         `json:"-"`
	At     time.Time     `json:"at"`
	File   string        `json:"file"`
	State  string        `json:"state"`
	Step   string        `json:"step"`
	Found  spec.Imported `json:"found"`
	Report []importLine  `json:"report"`
	Error  string        `json:"error"`
}

func (a *app) showImport(r *req) (any, error) {
	u, err := a.manage(r, r.id("id"))
	if err != nil {
		return nil, err
	}
	out := map[string]any{"import": nil}
	if i, err := row[anImport](r.Context(), a.db, `select * from imports where user_id=$1 order by id desc limit 1`, u.ID); err == nil {
		for n := range i.Found.Boxes { // only whether it is kept, never the hash
			if i.Found.Boxes[n].Hash != "" {
				i.Found.Boxes[n].Hash = "kept"
			}
		}
		out["import"] = i
	}
	if r.me.wholeServer() {
		var f struct {
			Folder string `json:"folder"`
			Files  []struct {
				Name  string `json:"name"`
				Bytes int64  `json:"bytes"`
			} `json:"files"`
		}
		if err := a.call(r.Context(), "import.files", struct{}{}, &f); err != nil {
			return nil, err
		}
		out["server"] = f
	}
	return out, nil
}

// newImport takes an upload, or the name of a file on the server, and starts
// reading it.
func (a *app) newImport(r *req) (any, error) {
	u, err := a.manage(r, r.id("id"))
	if err != nil {
		return nil, err
	}
	if _, err := a.hosting(r, u.ID); err != nil {
		return nil, err
	}
	ctx := context.WithoutCancel(r.Context())
	name := r.URL.Query().Get("file")
	if name != "" && (!r.me.wholeServer() || !spec.ImportFile(name) || strings.HasPrefix(name, "upload-")) {
		return nil, bad("this file cannot be used")
	}
	var old anImport
	if old, err = row[anImport](ctx, a.db, `select * from imports where user_id=$1 and state='ready' order by id desc limit 1`, u.ID); err == nil {
		a.call(ctx, "import.done", spec.Import{File: old.File, ID: old.ID}, nil) // not used after all
		a.db.Exec(ctx, `delete from imports where id=$1`, old.ID)
	}
	var id int64
	if err := a.db.QueryRow(ctx, `insert into imports(user_id,file,step) values($1,$2,'Uploading') on conflict do nothing returning id`, u.ID, name).Scan(&id); err != nil {
		return nil, bad("an import is running already")
	}
	r.detail = u.Username
	if name == "" {
		name = fmt.Sprintf("upload-%d.tar.gz", id)
		if err := a.importUpload(r.Context(), r.Request, id); err != nil {
			a.db.Exec(ctx, `update imports set state='failed',error=$2 where id=$1`, id, err.Error())
			return nil, err
		}
	}
	a.db.Exec(ctx, `update imports set file=$2,step='Reading the file' where id=$1`, id, name)
	go func() {
		var f spec.Imported
		if err := a.call(ctx, "import.look", spec.Import{File: name, ID: id}, &f); err != nil {
			a.db.Exec(ctx, `update imports set state='failed',error=$2 where id=$1`, id, err.Error())
			a.call(ctx, "import.done", spec.Import{File: name, ID: id}, nil)
			return
		}
		if _, err := a.db.Exec(ctx, `update imports set state='ready',step='',found=$2 where id=$1`, id, f); err != nil {
			log.Printf("import: %v", err)
		}
	}()
	return map[string]int64{"id": id}, nil
}

func (a *app) importUpload(ctx context.Context, hr *http.Request, id int64) error {
	rq, err := http.NewRequestWithContext(ctx, "POST", fmt.Sprintf("http://agent/v1/import.put?id=%d", id), hr.Body)
	if err != nil {
		return err
	}
	rq.ContentLength = hr.ContentLength
	res, err := a.agent.Do(rq)
	if err != nil {
		return errors.New("the upload was interrupted")
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		var e struct{ Error string }
		json.NewDecoder(res.Body).Decode(&e)
		return bad("%s", e.Error)
	}
	return nil
}

func (a *app) startImport(r *req) (any, error) {
	u, err := a.manage(r, r.id("id"))
	if err != nil {
		return nil, err
	}
	if _, err := a.hosting(r, u.ID); err != nil {
		return nil, err
	}
	var in struct{ Sites, DBs, Boxes []string }
	if err := r.body(&in); err != nil {
		return nil, err
	}
	i, err := row[anImport](r.Context(), a.db, `select * from imports where user_id=$1 order by id desc limit 1`, u.ID)
	if err != nil || i.State != "ready" {
		return nil, bad("choose a file first")
	}
	r.detail = i.Found.Username
	f := i.Found
	f.Sites = slices.DeleteFunc(f.Sites, func(s spec.ImportSite) bool { return !slices.Contains(in.Sites, s.Domain) })
	f.DBs = slices.DeleteFunc(f.DBs, func(d spec.ImportDB) bool { return !slices.Contains(in.DBs, d.Name) })
	f.Boxes = slices.DeleteFunc(f.Boxes, func(b spec.ImportBox) bool { return !slices.Contains(in.Boxes, b.Address) })
	if len(f.Sites)+len(f.DBs)+len(f.Boxes) == 0 {
		return nil, bad("choose something to bring over")
	}
	t, err := a.db.Exec(r.Context(), `update imports set state='running',step='Unpacking the file' where id=$1 and state='ready'`, i.ID)
	if err != nil || t.RowsAffected() == 0 {
		return nil, bad("it is running already")
	}
	go a.runImport(context.WithoutCancel(r.Context()), u, i.ID, i.File, f)
	return nil, nil
}

var reNotDB = regexp.MustCompile(`[^a-z0-9]+`)

func (a *app) runImport(ctx context.Context, u user, id int64, file string, f spec.Imported) {
	report := []importLine{}
	step := func(s string) {
		a.db.Exec(ctx, `update imports set step=$2,report=$3 where id=$1`, id, s, report)
	}
	add := func(what, name string, err error, text string) {
		if err != nil {
			text = err.Error()
			log.Printf("import of %s: %v", name, err)
		}
		report = append(report, importLine{what, name, err == nil, text})
	}
	in := spec.Import{File: file, ID: id, Sites: f.Sites, DBs: f.DBs, Boxes: f.Boxes}
	defer a.call(ctx, "import.done", spec.Import{File: file, ID: id}, nil)
	if err := a.call(ctx, "import.unpack", in, nil); err != nil {
		a.db.Exec(ctx, `update imports set state='failed',error=$2 where id=$1`, id, err.Error())
		return
	}

	names := []spec.Theirs{}
	for n, d := range f.DBs {
		step("Database " + d.Name)
		to, err := a.importDB(ctx, u, id, n, file, f.Username, d)
		text := ""
		if err == nil {
			names = append(names, spec.Theirs{Name: d.Name, To: to})
			text = "It is called " + to.Name + " here."
		}
		add("database", d.Name, err, text)
	}
	for n, s := range f.Sites {
		step("Website " + s.Domain)
		text, err := a.importSite(ctx, u, id, n, file, s, names)
		add("website", s.Domain, err, text)
	}
	for n, b := range f.Boxes {
		step("Mailbox " + b.Address)
		text, err := a.importBox(ctx, u, id, n, file, b)
		add("mailbox", b.Address, err, text)
	}
	if len(f.Boxes) > 0 {
		if err := a.syncMail(ctx); err != nil {
			add("mailbox", "Email settings", err, "")
		}
	}
	a.db.Exec(ctx, `update imports set state='done',step='',report=$2 where id=$1`, id, report)
}

func (a *app) importDB(ctx context.Context, u user, id int64, n int, file, was string, d spec.ImportDB) (spec.Database, error) {
	base := reNotDB.ReplaceAllString(strings.ToLower(strings.TrimPrefix(d.Name, was+"_")), "")
	if base == "" || base == "panel" {
		base = "db"
	}
	base = base[:min(len(base), 20)]
	to := spec.Database{Username: u.Username, Kind: "mysql", Password: randSecret(32)}
	err := func() error {
		a.change.Lock()
		defer a.change.Unlock()
		if err := a.room(ctx, u, "databases", "max_databases", "select count(*) from databases where user_id=$1"); err != nil {
			return err
		}
		for i := 1; ; i++ {
			to.Name = u.Username + "_" + base
			if i > 1 {
				to.Name += fmt.Sprint(i)
			}
			var taken bool
			if err := a.db.QueryRow(ctx, `select exists(select 1 from databases where name=$1)`, to.Name).Scan(&taken); err != nil {
				return err
			}
			if !taken {
				break
			}
		}
		return a.addDatabase(ctx, u, "mysql", to.Name, to.Password, 0)
	}()
	if err != nil {
		return to, err
	}
	if err := a.call(ctx, "import.db", spec.Import{File: file, ID: id, N: n, Database: to}, nil); err != nil {
		a.removeDatabase(ctx, u.Username, database{Name: to.Name, Kind: "mysql"})
		if i := strings.LastIndex(err.Error(), "ERROR "); i >= 0 { // MariaDB repeats the whole statement before it
			return to, bad("the file could not be loaded: %s", err.Error()[i:])
		}
		return to, err
	}
	return to, nil
}

func (a *app) importSite(ctx context.Context, u user, id int64, n int, file string, s spec.ImportSite, names []spec.Theirs) (string, error) {
	d, err := cleanDomain(s.Domain)
	if err != nil {
		return "", err
	}
	kind := "php"
	if s.Kind == "wordpress" {
		kind = "wordpress"
	}
	text := []string{}
	rt, err := a.pick(ctx, kind, s.PHP)
	if err != nil {
		if rt, err = a.pick(ctx, kind, ""); err != nil {
			return "", err
		}
		text = append(text, fmt.Sprintf("It had PHP %s and has PHP %s now, because this server does not offer the old one.", s.PHP, rt.Version))
	}
	var x site
	if err := func() error {
		a.change.Lock()
		defer a.change.Unlock()
		if err := a.free(ctx, d, u.ID); err != nil {
			return err
		}
		if err := a.room(ctx, u, "websites", "max_sites", "select count(*) from sites where user_id=$1"); err != nil {
			return err
		}
		var taken bool
		if err := a.db.QueryRow(ctx, `select exists(select 1 from sites where domain=$1)`, d).Scan(&taken); err != nil {
			return err
		}
		if taken {
			return bad("this account has a website with this name already; delete it first")
		}
		var sid int64
		if err := a.db.QueryRow(ctx, `insert into sites(user_id,domain,kind,port,version,build) select $1,$2,$3,p,$4,$5 from generate_series(20000,29999) p where p not in (select port from sites) limit 1 returning id`, u.ID, d, kind, rt.Version, rt.Build).Scan(&sid); err != nil {
			return err
		}
		var err error
		x, err = row[site](ctx, a.db, siteQ+"where s.id=$1", sid)
		return err
	}(); err != nil {
		return "", err
	}
	defer a.siteLock(x.ID)()
	sp := x.spec()
	var out struct{ Used, Left []string }
	if err := a.call(ctx, "import.site", spec.Import{File: file, ID: id, N: n, Site: &sp, Names: names}, &out); err != nil {
		if e := a.removeSite(ctx, x); e != nil {
			err = fmt.Errorf("%w (and cleaning up failed: %v)", err, e)
		}
		return "", err
	}
	for _, db := range out.Used {
		a.db.Exec(ctx, `update databases set site_id=$2 where name=$1 and user_id=$3`, db, x.ID, u.ID)
	}
	if len(out.Left) > 0 {
		text = append(text, "These files still name an old database: "+strings.Join(out.Left, ", ")+". Put the new name in them, and a new password from the page Databases.")
	}
	if err := a.ensureZone(ctx, u.ID, d); err != nil {
		text = append(text, "Its DNS zone was not made: "+err.Error())
	}
	return strings.Join(text, " "), nil
}

func (a *app) importBox(ctx context.Context, u user, id int64, n int, file string, b spec.ImportBox) (string, error) {
	local, domain, _ := strings.Cut(b.Address, "@")
	hash, text := b.Hash, "Its password stays the same."
	if hash == "" {
		var err error
		if hash, err = mailHash(randSecret(32)); err != nil {
			return "", err
		}
		text = "Its old password could not be kept; give it a new one under Email."
	}
	if err := func() error {
		a.change.Lock()
		defer a.change.Unlock()
		m, err := row[mailDomain](ctx, a.db, `select id,user_id,domain,token,verified,dkim from mail_domains where domain=$1 and user_id=$2`, domain, u.ID)
		if err != nil {
			if m, err = a.makeMailDomain(ctx, u, domain); err != nil {
				return err
			}
		}
		if err := a.room(ctx, u, "mailboxes", "max_mailboxes", "select count(*) from mailboxes b join mail_domains d on d.id=b.domain_id where d.user_id=$1"); err != nil {
			return err
		}
		t, err := a.db.Exec(ctx, `insert into mailboxes(domain_id,local,hash,quota_mb) values($1,$2,$3,$4) on conflict do nothing`, m.ID, local, hash, b.QuotaMB)
		if err == nil && t.RowsAffected() == 0 {
			err = bad("this mailbox is here already")
		}
		return err
	}(); err != nil {
		return "", err
	}
	if err := a.forgetMail(ctx, domain, local); err != nil {
		return "", err
	}
	var out struct{ Added int }
	if err := a.call(ctx, "import.mail", spec.Import{File: file, ID: id, N: n, Mailbox: b.Address}, &out); err != nil {
		return "", err
	}
	return fmt.Sprintf("%d messages. %s", out.Added, text), nil
}
