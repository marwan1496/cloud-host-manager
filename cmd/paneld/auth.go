// Copyright (C) 2026 Marwan Shokry
// SPDX-License-Identifier: AGPL-3.0-only. Additional terms: see NOTICE

package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/argon2"

	"hostpanel/internal/spec"
	"hostpanel/internal/totp"
)

const cookieName = "__Host-panel"

type user struct {
	ID         int64      `json:"id"`
	Username   string     `json:"username"`
	Email      string     `json:"email"`
	Name       string     `json:"name"`
	Role       string     `json:"role"`
	ParentID   *int64     `json:"parent_id"`
	PlanID     *int64     `json:"plan_id"`
	Status     string     `json:"status"`
	Off        bool       `json:"off"`
	RenewsOn   *time.Time `json:"renews_on"`
	PriceCents int        `json:"price_cents"`
	Currency   string     `json:"currency"`
	Months     int        `json:"period_months" db:"period_months"`
	TOTPOn     bool       `json:"totp_on" db:"totp_on"`
	CreatedAt  time.Time  `json:"created_at"`
	PlanName   string     `json:"plan_name"`
	ParentName string     `json:"parent_name"`
	Sites      int        `json:"sites"`
	RoleID     *int64     `json:"role_id"`
	RoleName   string     `json:"role_name"`
	Perms      perms      `json:"perms"`
	DiskUsed   int64      `json:"disk_used"`
	MailUsed   int64      `json:"mail_used"`
	DBUsed     int64      `json:"db_used" db:"db_used"` // the part of disk_used in databases
	DiskFull   bool       `json:"disk_full"`
	MailHour   *int       `json:"mail_hour"`
	MailDay    *int       `json:"mail_day"`
	MailBlock  string     `json:"mail_block"`
	PwHash     string     `json:"-"`
	TOTPSecret string     `json:"-" db:"totp_secret"`
	TOTPLast   int64      `json:"-" db:"totp_last"`
}

const userCols = `u.id,u.username,u.email,u.name,u.role,u.parent_id,u.plan_id,u.status,is_off(u.id) as off,u.renews_on,u.price_cents,u.currency,u.period_months,
 u.totp_on,u.totp_secret,u.totp_last,u.pw_hash,u.created_at,coalesce(p.name,'') as plan_name,coalesce(o.username,'') as parent_name,
 u.role_id,coalesce(r.name,'') as role_name,coalesce(r.perms,u.perms) as perms,u.disk_used,u.mail_used,u.db_used,u.disk_full,u.mail_hour,u.mail_day,u.mail_block,
 (select count(*) from sites s where s.user_id=u.id)::int as sites
 from users u left join plans p on p.id=u.plan_id left join users o on o.id=u.parent_id left join roles r on r.id=u.role_id `

func randToken(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// randSecret returns letters and digits only, so it is safe in any setting file.
func randSecret(n int) string {
	const abc = "abcdefghijkmnpqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	b := make([]byte, 0, n)
	for x := make([]byte, 1); len(b) < n; {
		rand.Read(x)
		if int(x[0]) < 256/len(abc)*len(abc) {
			b = append(b, abc[int(x[0])%len(abc)])
		}
	}
	return string(b)
}

func hashPassword(pw string) string {
	salt := make([]byte, 16)
	rand.Read(salt)
	k := argon2.IDKey([]byte(pw), salt, 3, 64<<10, 2, 32)
	return base64.RawStdEncoding.EncodeToString(salt) + "$" + base64.RawStdEncoding.EncodeToString(k)
}

func checkPassword(hash, pw string) bool {
	s, k, _ := strings.Cut(hash, "$")
	salt, _ := base64.RawStdEncoding.DecodeString(s)
	want, _ := base64.RawStdEncoding.DecodeString(k)
	got := argon2.IDKey([]byte(pw), salt, 3, 64<<10, 2, 32)
	return len(want) == 32 && subtle.ConstantTimeCompare(want, got) == 1
}

func goodPassword(pw string) error {
	if len(pw) < 12 || len(pw) > 200 {
		return bad("the password must have at least 12 characters")
	}
	return nil
}

var dummyHash = hashPassword(randToken(16))

// limiter slows password guessing: 10 failures per key in 15 minutes. A username
// gets 100, so that a stranger cannot easily lock its owner out.
type limiter struct {
	mu sync.Mutex
	m  map[string][]time.Time
}

func (l *limiter) blocked(keys ...string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, k := range keys {
		var keep []time.Time
		for _, t := range l.m[k] {
			if time.Since(t) < 15*time.Minute {
				keep = append(keep, t)
			}
		}
		if len(keep) == 0 {
			delete(l.m, k)
		} else {
			l.m[k] = keep
		}
		limit := 10
		if strings.HasPrefix(k, "user:") {
			limit = 100
		}
		if len(keep) >= limit {
			return true
		}
	}
	return false
}

func (l *limiter) fail(keys ...string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.m == nil {
		l.m = map[string][]time.Time{}
	}
	for _, k := range keys {
		l.m[k] = append(l.m[k], time.Now())
	}
}

// forgive takes back one count, once the password turned out to be right.
func (l *limiter) forgive(keys ...string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, k := range keys {
		if n := len(l.m[k]); n > 0 {
			l.m[k] = l.m[k][:n-1]
		}
	}
}

func (a *app) login(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("X-Panel") != "1" {
		fail(w, userErr{403, "missing request header"})
		return
	}
	var in struct{ Username, Password, Code string }
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<14)).Decode(&in); err != nil {
		fail(w, bad("enter your username and password"))
		return
	}
	in.Username = strings.ToLower(strings.TrimSpace(in.Username))
	keys := []string{"ip:" + clientIP(r), "user:" + in.Username}
	if a.limiter.blocked(keys...) {
		fail(w, userErr{429, "too many attempts; try again in 15 minutes"})
		return
	}
	// counted before the check, so parallel guesses cannot slip past
	a.limiter.fail(keys...)
	u, err := row[user](r.Context(), a.db, "select "+userCols+"where u.username=$1", in.Username)
	hash := dummyHash
	if err == nil {
		hash = u.PwHash
	}
	if ok := checkPassword(hash, in.Password); !ok || err != nil {
		a.log(r, in.Username, 0, "Failed sign-in", "", nil)
		fail(w, userErr{401, "the username or password is wrong"})
		return
	}
	if u.Off {
		fail(w, userErr{403, "this account is deactivated; contact your hosting provider"})
		return
	}
	if u.TOTPOn {
		if in.Code == "" {
			a.limiter.forgive(keys...)
			send(w, 200, map[string]bool{"need_code": true})
			return
		}
		if !a.useCode(r.Context(), u, in.Code) {
			fail(w, userErr{401, "that code is not right"})
			return
		}
	}
	tok := randToken(32)
	h := sha256.Sum256([]byte(tok))
	if _, err := a.db.Exec(r.Context(), `insert into sessions values($1,$2,now()+interval '12 hours')`, h[:], u.ID); err != nil {
		fail(w, err)
		return
	}
	a.db.Exec(r.Context(), `delete from sessions where expires_at<now()`)
	a.limiter.forgive(keys...)
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: tok, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: 12 * 3600})
	a.log(r, u.Username, u.ID, "Signed in", "", nil)
	send(w, 200, map[string]bool{"ok": true})
}

func (a *app) session(r *http.Request) (user, []byte, error) {
	c, err := r.Cookie(cookieName)
	if err != nil {
		return user{}, nil, err
	}
	h := sha256.Sum256([]byte(c.Value))
	u, err := a.sessionUser(r.Context(), h[:])
	return u, h[:], err
}

func (a *app) sessionUser(ctx context.Context, hash []byte) (user, error) {
	u, err := row[user](ctx, a.db, "select "+userCols+"join sessions x on x.user_id=u.id where x.token_hash=$1 and x.expires_at>now()", hash)
	if err == nil && u.Off {
		err = errors.New("deactivated")
	}
	return u, err
}

func (a *app) logout(r *req) (any, error) {
	_, err := a.db.Exec(r.Context(), `delete from sessions where token_hash=$1`, r.sess)
	http.SetCookie(r.w, &http.Cookie{Name: cookieName, Path: "/", Secure: true, HttpOnly: true, MaxAge: -1})
	return nil, err
}

func (a *app) getMe(r *req) (any, error) {
	return map[string]any{"user": r.me, "host": a.cfg.Host, "ipv4": a.cfg.IPv4, "nameservers": a.cfg.Nameservers, "web_server": a.cfg.WebServer, "web_port": a.cfg.webPort(), "n8n": a.setting(r.Context(), "n8n_for_clients") == "1", "laptop": a.cfg.Laptop, "webmail": "https://" + a.cfg.Host + ":8445/"}, nil
}

func (a *app) changeMyPassword(r *req) (any, error) {
	var in struct{ Current, Password string }
	if err := r.body(&in); err != nil {
		return nil, err
	}
	r.target = r.me.ID
	key := fmt.Sprint("pw:", r.me.ID)
	if a.limiter.blocked(key) {
		return nil, userErr{429, "too many attempts; try again in 15 minutes"}
	}
	if !checkPassword(r.me.PwHash, in.Current) {
		a.limiter.fail(key)
		return nil, bad("your current password is wrong")
	}
	if err := goodPassword(in.Password); err != nil {
		return nil, err
	}
	if _, err := a.db.Exec(r.Context(), `update users set pw_hash=$1 where id=$2`, hashPassword(in.Password), r.me.ID); err != nil {
		return nil, err
	}
	_, err := a.db.Exec(r.Context(), `delete from sessions where user_id=$1 and token_hash<>$2`, r.me.ID, r.sess)
	return nil, err
}

/* ---- two-step sign-in (RFC 6238) ---- */

// useCode accepts each code once.
func (a *app) useCode(ctx context.Context, u user, code string) bool {
	step, ok := totp.Match(u.TOTPSecret, code)
	if !ok {
		return false
	}
	t, err := a.db.Exec(ctx, `update users set totp_last=$1 where id=$2 and totp_last<$1`, step, u.ID)
	return err == nil && t.RowsAffected() == 1
}

func (a *app) setTOTP(r *req) (any, error) {
	var in struct{ Action, Code, Password string }
	if err := r.body(&in); err != nil {
		return nil, err
	}
	r.target, r.detail = r.me.ID, in.Action
	key := fmt.Sprint("pw:", r.me.ID)
	if a.limiter.blocked(key) {
		return nil, userErr{429, "too many attempts; try again in 15 minutes"}
	}
	switch in.Action {
	case "start":
		if r.me.TOTPOn {
			return nil, bad("two-step sign-in is already on")
		}
		s := totp.Secret()
		_, err := a.db.Exec(r.Context(), `update users set totp_secret=$1, totp_last=0 where id=$2`, s, r.me.ID)
		return map[string]string{"secret": s, "uri": fmt.Sprintf("otpauth://totp/%s:%s?secret=%s&issuer=%s", a.cfg.Host, r.me.Username, s, a.cfg.Host)}, err
	case "on":
		if r.me.TOTPOn || r.me.TOTPSecret == "" || !a.useCode(r.Context(), r.me, in.Code) {
			a.limiter.fail(key)
			return nil, bad("that code is not right")
		}
		_, err := a.db.Exec(r.Context(), `update users set totp_on=true where id=$1`, r.me.ID)
		return nil, err
	case "off":
		if !checkPassword(r.me.PwHash, in.Password) {
			a.limiter.fail(key)
			return nil, bad("the password is wrong")
		}
		_, err := a.db.Exec(r.Context(), `update users set totp_on=false, totp_secret='' where id=$1`, r.me.ID)
		return nil, err
	}
	return nil, bad("unknown action")
}

/* ---- commands for the server owner ---- */

func (a *app) command(ctx context.Context, args []string) error {
	switch args[0] {
	case "create-admin", "reset-password":
		if len(args) < 2 || !spec.Username(args[1]) {
			return errors.New("usage: paneld create-admin <username> <email>   (password on standard input)")
		}
		pw, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		pw = strings.TrimSpace(pw)
		if err := goodPassword(pw); err != nil {
			return err
		}
		if args[0] == "create-admin" {
			if len(args) < 3 || !spec.Email(args[2]) {
				return errors.New("an email address is required")
			}
			_, err := a.db.Exec(ctx, `insert into users(username,email,name,pw_hash,role) values($1,$2,$1,$3,'admin')`, args[1], args[2], hashPassword(pw))
			return err
		}
		t, err := a.db.Exec(ctx, `update users set pw_hash=$1, totp_on=false where username=$2`, hashPassword(pw), args[1])
		if err == nil && t.RowsAffected() == 0 {
			err = errors.New("no such user")
		}
		return err
	case "update-software":
		return a.updateSoftware(ctx)
	case "reapply":
		return a.reapply(ctx)
	case "integration":
		if len(args) == 2 {
			return a.integration(ctx, args[1])
		}
	}
	return errors.New("commands: create-admin, reset-password, update-software, reapply, integration")
}
