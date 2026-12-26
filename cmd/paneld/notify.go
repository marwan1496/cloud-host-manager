// Copyright (C) 2026 Marwan Shokry
// SPDX-License-Identifier: AGPL-3.0-only. Additional terms: see NOTICE

package main

import (
	"context"
	"fmt"
	"io"
	"log"
	"mime"
	"net"
	"net/smtp"
	"time"
)

// keepers returns who looks after an account: its reseller, or else the owner
// of the server and staff who may see the menu. Account 0 is the server.
func (a *app) keepers(ctx context.Context, userID int64, menu string) []int64 {
	ls, err := rows[struct{ ID int64 }](ctx, a.db, `
	 with recursive up as (select id,parent_id,role from users where id=$1 union all select u.id,u.parent_id,u.role from users u join up on u.id=up.parent_id),
	 res as (select id from up where role='reseller' and id<>$1)
	 select id from res union select u.id from users u left join roles r on r.id=u.role_id
	  where not exists (select 1 from res) and (u.role='admin' or u.role='staff' and r.perms ? $2)`, userID, menu)
	if err != nil {
		log.Printf("notices: %v", err)
	}
	out := []int64{}
	for _, l := range ls {
		out = append(out, l.ID)
	}
	return out
}

// owners are the people whose hosting it is: the account and its client.
func (a *app) owners(ctx context.Context, userID int64) []int64 {
	out := []int64{userID}
	var p int64
	if a.db.QueryRow(ctx, `select p.id from users u join users p on p.id=u.parent_id where u.id=$1 and p.role='client'`, userID).Scan(&p) == nil {
		out = append(out, p)
	}
	return out
}

// notify puts a notice in the panel, and sends it by email too if asked. The
// key stops the same notice from being sent twice.
func (a *app) notify(ctx context.Context, to []int64, key, level, body, link string, email bool) {
	for _, id := range to {
		var addr string
		err := a.db.QueryRow(ctx, `with n as (insert into notifications(user_id,key,level,body,link) values($1,$2,$3,$4,$5) on conflict (user_id,key) do nothing returning user_id)
		 select u.email from n join users u on u.id=n.user_id`, id, key, level, body, link).Scan(&addr)
		if err != nil { // no row: it was sent before
			continue
		}
		if email {
			go a.mail(addr, body, body+"\r\n\r\nOpen the panel: https://"+a.cfg.Host+":8443"+link)
		}
	}
}

func (a *app) mail(to, subject, body string) {
	from := "panel@" + a.cfg.Host
	if r := []rune(subject); len(r) > 120 {
		subject = string(r[:117]) + "..."
	}
	msg := fmt.Sprintf("From: CHM <%s>\r\nTo: %s\r\nSubject: %s\r\nDate: %s\r\nMessage-ID: <%s@%s>\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=utf-8\r\nContent-Transfer-Encoding: 8bit\r\n\r\n%s\r\n",
		from, to, mime.QEncoding.Encode("utf-8", subject), time.Now().Format(time.RFC1123Z), randToken(12), a.cfg.Host, body)
	if err := sendLocal(from, to, msg); err != nil {
		log.Printf("notice by email: %v", err) // the notice in the panel is still there
	}
}

// sendLocal gives an email to this server's own mail program. It never leaves
// the machine on the way there, so it needs no encryption.
func sendLocal(from, to, msg string) error {
	conn, err := net.DialTimeout("tcp", "127.0.0.1:25", 10*time.Second)
	if err != nil {
		return err
	}
	conn.SetDeadline(time.Now().Add(time.Minute))
	c, err := smtp.NewClient(conn, "127.0.0.1")
	if err != nil {
		conn.Close()
		return err
	}
	defer c.Close()
	if err := c.Mail(from); err != nil {
		return err
	}
	if err := c.Rcpt(to); err != nil {
		return err
	}
	w, err := c.Data()
	if err != nil {
		return err
	}
	if _, err := io.WriteString(w, msg); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	return c.Quit()
}
