// Copyright (C) 2026 Marwan Shokry
// SPDX-License-Identifier: AGPL-3.0-only. Additional terms: see NOTICE

package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"strconv"
	"strings"
	"time"
)

/* ---- sending limits ----
   The mail server asks here before it takes a message from a signed-in
   mailbox. Each recipient counts as one email. */

type mailAccount struct {
	ID        int64
	Username  string
	Hour, Day int
	Block     string
	Blocked   bool // this mailbox only
	Off       bool
}

const mailAccountQ = `select u.id,u.username,coalesce(u.mail_hour,p.mail_hour) as hour,coalesce(u.mail_day,p.mail_day) as day,u.mail_block as block,b.blocked,is_off(u.id) as off
 from mailboxes b join mail_domains d on d.id=b.domain_id join users u on u.id=d.user_id join plans p on p.id=u.plan_id where b.local||'@'||d.domain=$1`

func (a *app) policyLoop() {
	l, err := net.Listen("tcp", "127.0.0.1:9003")
	if err != nil {
		log.Fatal("email limits: ", err)
	}
	for {
		c, err := l.Accept()
		if err != nil {
			continue
		}
		go func() {
			defer c.Close()
			r := bufio.NewReader(c)
			for {
				at := map[string]string{}
				for {
					c.SetReadDeadline(time.Now().Add(10 * time.Minute))
					l, err := r.ReadString('\n')
					if err != nil || len(at) > 100 {
						return
					}
					l = strings.TrimRight(l, "\r\n")
					if l == "" {
						break
					}
					k, v, _ := strings.Cut(l, "=")
					at[k] = v
				}
				n, _ := strconv.Atoi(at["recipient_count"])
				fmt.Fprintf(c, "action=%s\n\n", a.maySend(context.Background(), strings.ToLower(at["sasl_username"]), max(n, 1)))
			}
		}()
	}
}

func (a *app) maySend(ctx context.Context, box string, n int) string {
	if box == "" {
		return "DUNNO"
	}
	a.sendMu.Lock()
	defer a.sendMu.Unlock()
	u, err := row[mailAccount](ctx, a.db, mailAccountQ, box)
	if err != nil {
		log.Printf("email limits for %s: %v", box, err)
		return "451 4.7.1 The panel cannot check this mailbox now. Try again later."
	}
	if u.Off || u.Block != "" || u.Blocked {
		return "554 5.7.1 Sending is off for this mailbox. The hosting panel says why."
	}
	var hour, day, refused int
	if err := a.db.QueryRow(ctx, `select coalesce(sum(sent) filter (where hour>now()-interval '1 hour'),0)::int,coalesce(sum(sent),0)::int,coalesce(sum(refused) filter (where hour>now()-interval '1 hour'),0)::int
	 from mail_sent where user_id=$1 and hour>now()-interval '24 hours'`, u.ID).Scan(&hour, &day, &refused); err != nil {
		return "451 4.7.1 The panel cannot check this mailbox now. Try again later."
	}
	over := ""
	switch {
	case hour+n > u.Hour:
		over = fmt.Sprintf("%d emails an hour", u.Hour)
	case day+n > u.Day:
		over = fmt.Sprintf("%d emails a day", u.Day)
	}
	col := "sent"
	if over != "" {
		col = "refused"
	}
	// counted in blocks of five minutes, so an hour is any 60 minutes
	if _, err := a.db.Exec(ctx, `insert into mail_sent(user_id,box,hour,`+col+`) values($1,$2,date_bin('5 minutes',now(),'2020-01-01'),$3) on conflict (box,hour) do update set `+col+`=mail_sent.`+col+`+$3`, u.ID, box, n); err != nil {
		log.Printf("email limits: %v", err)
	}
	if over == "" {
		return "DUNNO"
	}
	// someone who keeps going far past the limit is a spam risk
	if refused+n >= max(20, u.Hour/2) {
		why := fmt.Sprintf("%s tried to send far more than %s", box, over)
		go a.blockMail(ctx, u.ID, u.Username, why)
		return "554 5.7.1 This account sent too many emails, so sending is off. The hosting panel says how to appeal."
	}
	return "451 4.7.1 This account reached its limit of " + over + ". Try again later."
}

func (a *app) blockMail(ctx context.Context, id int64, username, why string) {
	t, err := a.db.Exec(ctx, `update users set mail_block=$2,mail_block_at=now() where id=$1 and mail_block=''`, id, why)
	if err != nil || t.RowsAffected() == 0 {
		return
	}
	k := fmt.Sprintf("mailblock:%d:%d", id, time.Now().Unix())
	a.notify(ctx, a.keepers(ctx, id, "email"), k, "bad", fmt.Sprintf("Email sending is off for %s: %s.", username, why), fmt.Sprintf("/accounts/%d/email", id), true)
	a.notify(ctx, a.owners(ctx, id), k, "bad", fmt.Sprintf("Email sending is off for %s: %s. You can still receive email. Open Email in the panel to appeal.", username, why), fmt.Sprintf("/accounts/%d/email", id), true)
	if err := a.syncMail(ctx); err != nil {
		log.Printf("email block: %v", err)
	}
}

type mailState struct {
	Hour      int        `json:"hour"`
	Day       int        `json:"day"`
	SentHour  int        `json:"sent_hour"`
	SentDay   int        `json:"sent_day"`
	Block     string     `json:"block"`
	BlockAt   *time.Time `json:"block_at"`
	OwnLimits bool       `json:"own_limits"`
	Appeal    *appeal    `json:"appeal" db:"-"`
}

func (a *app) mailStateOf(ctx context.Context, id int64) (mailState, error) {
	m, err := row[mailState](ctx, a.db, `select coalesce(u.mail_hour,p.mail_hour) as hour,coalesce(u.mail_day,p.mail_day) as day,u.mail_hour is not null or u.mail_day is not null as own_limits,u.mail_block as block,u.mail_block_at as block_at,
	 (select coalesce(sum(sent),0) from mail_sent m where m.user_id=u.id and hour>now()-interval '1 hour')::int as sent_hour,
	 (select coalesce(sum(sent),0) from mail_sent m where m.user_id=u.id and hour>now()-interval '24 hours')::int as sent_day
	 from users u join plans p on p.id=u.plan_id where u.id=$1`, id)
	if err == nil {
		if p, e := row[appeal](ctx, a.db, appealQ+`where p.user_id=$1 order by p.id desc limit 1`, id); e == nil {
			m.Appeal = &p
		}
	}
	return m, err
}

/* ---- appeals ---- */

type appeal struct {
	ID         int64      `json:"id"`
	UserID     int64      `json:"user_id"`
	Username   string     `json:"username"`
	Reason     string     `json:"reason"`
	What       string     `json:"what"`
	Fix        string     `json:"fix"`
	Status     string     `json:"status"`
	Answer     string     `json:"answer"`
	At         time.Time  `json:"at"`
	AnsweredAt *time.Time `json:"answered_at"`
	AnsweredBy string     `json:"-"`
}

const appealQ = `select p.*,u.username from appeals p join users u on u.id=p.user_id `

func (a *app) sendAppeal(r *req) (any, error) {
	u, err := a.hosting(r, r.id("id"))
	if err != nil {
		return nil, err
	}
	var in struct{ What, Fix string }
	if err := r.body(&in); err != nil {
		return nil, err
	}
	in.What, in.Fix = strings.TrimSpace(in.What), strings.TrimSpace(in.Fix)
	if u.MailBlock == "" {
		return nil, bad("sending is not off for this account")
	}
	if len(in.What) < 10 || len(in.What) > 3000 || len(in.Fix) < 10 || len(in.Fix) > 3000 {
		return nil, bad("answer both questions in a sentence or more")
	}
	var id int64
	if err := a.db.QueryRow(r.Context(), `insert into appeals(user_id,reason,what,fix) values($1,$2,$3,$4) on conflict do nothing returning id`, u.ID, u.MailBlock, in.What, in.Fix).Scan(&id); err != nil {
		return nil, bad("your appeal was sent already; you get a notice when it is answered")
	}
	a.notify(r.Context(), a.keepers(r.Context(), u.ID, "email"), fmt.Sprintf("appeal:%d", id), "warn", fmt.Sprintf("%s asks to turn email sending on again.", u.Username), "/email", true)
	return nil, nil
}

func (a *app) answerAppeal(r *req) (any, error) {
	p, err := row[appeal](r.Context(), a.db, appealQ+`where p.id=$1`, r.id("appeal"))
	if err != nil {
		return nil, errDenied
	}
	u, err := a.open(r, p.UserID)
	if err != nil {
		return nil, err
	}
	var in struct {
		Approve bool
		Answer  string
	}
	if err := r.body(&in); err != nil {
		return nil, err
	}
	in.Answer = strings.TrimSpace(in.Answer)
	if len(in.Answer) > 3000 {
		return nil, bad("the answer is too long")
	}
	st, body := "declined", "Your appeal was declined, so email sending stays off for "+u.Username+"."
	if in.Approve {
		st, body = "approved", "Email sending is on again for "+u.Username+"."
	}
	r.detail = u.Username + " " + st
	t, err := a.db.Exec(r.Context(), `update appeals set status=$2,answer=$3,answered_at=now(),answered_by=$4 where id=$1 and status='open'`, p.ID, st, in.Answer, r.me.Username)
	if err != nil {
		return nil, err
	}
	if t.RowsAffected() == 0 {
		return nil, bad("this appeal was answered already")
	}
	if in.Approve {
		if err := a.unblockMail(r.Context(), u.ID); err != nil {
			return nil, err
		}
	}
	if in.Answer != "" {
		body += " " + in.Answer
	}
	a.notify(r.Context(), a.owners(r.Context(), u.ID), fmt.Sprintf("answer:%d", p.ID), "info", body, fmt.Sprintf("/accounts/%d/email", u.ID), true)
	return nil, nil
}

func (a *app) unblockMail(ctx context.Context, id int64) error {
	if _, err := a.db.Exec(ctx, `update users set mail_block='',mail_block_at=null where id=$1`, id); err != nil {
		return err
	}
	if _, err := a.db.Exec(ctx, `update mail_sent set refused=0 where user_id=$1`, id); err != nil {
		return err
	}
	return a.syncMail(ctx)
}

/* ---- the email screen of the server ---- */

type boxRow struct {
	ID       int64  `json:"id"`
	Address  string `json:"address"`
	UserID   int64  `json:"user_id"`
	Username string `json:"username"`
	QuotaMB  int    `json:"quota_mb"`
	Blocked  bool   `json:"blocked"`
	Off      bool   `json:"off"`
	SentHour int    `json:"sent_hour"`
	SentDay  int    `json:"sent_day"`
}

func (a *app) allEmail(r *req) (any, error) {
	id, as := r.me.see()
	bs, err := rows[boxRow](r.Context(), a.db, `select b.id,b.local||'@'||d.domain as address,u.id as user_id,u.username,b.quota_mb,b.blocked,is_off(u.id) or u.mail_block<>'' as off,
	 coalesce(m.h,0)::int as sent_hour,coalesce(m.d,0)::int as sent_day
	 from mailboxes b join mail_domains d on d.id=b.domain_id join users u on u.id=d.user_id
	 left join (select box,sum(sent) filter (where hour>now()-interval '1 hour') as h,sum(sent) as d from mail_sent where hour>now()-interval '24 hours' group by box) m on m.box=b.local||'@'||d.domain
	 where $2='admin' or u.id in (select below($1)) order by sent_day desc,address`, id, as)
	if err != nil {
		return nil, err
	}
	ps, err := rows[appeal](r.Context(), a.db, appealQ+`where $2='admin' or u.id in (select below($1)) order by p.status='open' desc,p.id desc limit 50`, id, as)
	if err != nil {
		return nil, err
	}
	off, err := rows[struct {
		ID       int64     `json:"id"`
		Username string    `json:"username"`
		Reason   string    `json:"reason"`
		At       time.Time `json:"at"`
	}](r.Context(), a.db, `select id,username,mail_block as reason,coalesce(mail_block_at,now()) as at from users where mail_block<>'' and ($2='admin' or id in (select below($1))) order by 4 desc`, id, as)
	return map[string]any{"mailboxes": bs, "appeals": ps, "blocked": off}, err
}

func (a *app) emailQueue(r *req) (any, error) {
	var out json.RawMessage
	return &out, a.call(r.Context(), "mail.queue", struct{}{}, &out)
}

func (a *app) emailUnqueue(r *req) (any, error) {
	var in struct {
		ID     string `json:"id"`
		Sender string `json:"sender"`
		Retry  bool   `json:"retry"`
	}
	if err := r.body(&in); err != nil {
		return nil, err
	}
	r.detail = in.ID + in.Sender
	return nil, a.call(r.Context(), "mail.unqueue", in, nil)
}

func (a *app) emailLog(r *req) (any, error) {
	var out json.RawMessage
	return &out, a.call(r.Context(), "mail.log", map[string]string{"address": strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))}, &out)
}

// accountLog shows a customer the deliveries of one of their own domains.
func (a *app) accountLog(r *req) (any, error) {
	d, err := row[mailDomain](r.Context(), a.db, `select id,user_id,domain,token,verified,dkim from mail_domains where id=$1`, r.id("domain"))
	if err != nil {
		return nil, errDenied
	}
	if _, err := a.open(r, d.UserID); err != nil {
		return nil, err
	}
	var out json.RawMessage
	return &out, a.call(r.Context(), "mail.log", map[string]string{"address": d.Domain}, &out)
}

// blockMailbox turns sending of one mailbox off or on.
func (a *app) blockMailbox(r *req) (any, error) {
	b, err := a.mailbox(r)
	if err != nil {
		return nil, err
	}
	var in struct{ Blocked bool }
	if err := r.body(&in); err != nil {
		return nil, err
	}
	if _, err := a.db.Exec(r.Context(), `update mailboxes set blocked=$2 where id=$1`, b.ID, in.Blocked); err != nil {
		return nil, err
	}
	return nil, a.syncMail(r.Context())
}

// accountMail sets an account's own limits, or turns its sending off or on.
func (a *app) accountMail(r *req) (any, error) {
	u, err := a.manage(r, r.id("id"))
	if err != nil {
		return nil, err
	}
	var in struct {
		Hour, Day *int
		Block     *string
		Unblock   bool
	}
	if err := r.body(&in); err != nil {
		return nil, err
	}
	r.detail = u.Username
	switch {
	case in.Unblock:
		a.db.Exec(r.Context(), `update appeals set status='approved',answered_at=now(),answered_by=$2 where user_id=$1 and status='open'`, u.ID, r.me.Username)
		return nil, a.unblockMail(r.Context(), u.ID)
	case in.Block != nil:
		why := strings.TrimSpace(*in.Block)
		if why == "" || len(why) > 300 {
			return nil, bad("give the reason; the customer sees it")
		}
		a.blockMail(context.WithoutCancel(r.Context()), u.ID, u.Username, why)
		return nil, nil
	}
	for _, v := range []*int{in.Hour, in.Day} {
		if v != nil && (*v < 0 || *v > 1000000) {
			return nil, bad("check the limits")
		}
	}
	hour, day := 0, 0
	if in.Hour != nil {
		hour = *in.Hour
	}
	if in.Day != nil {
		day = *in.Day
	}
	if err := a.mailCap(r, hour, day); err != nil {
		return nil, err
	}
	_, err = a.db.Exec(r.Context(), `update users set mail_hour=$2,mail_day=$3 where id=$1`, u.ID, in.Hour, in.Day)
	return nil, err
}
