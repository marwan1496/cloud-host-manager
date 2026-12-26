// Copyright (C) 2026 Marwan Shokry
// SPDX-License-Identifier: AGPL-3.0-only. Additional terms: see NOTICE

package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/subtle"
	"encoding/binary"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"golang.org/x/crypto/ssh"
)

/* SSH and SFTP for each website, on port 2222. The username is the website's
   domain. The person lands inside that website's container, never on the
   server: this program has no rights there itself, and the server's own SSH on
   port 22 knows nothing of customers. */

func hostKey() (ssh.Signer, error) {
	path := env("STATE_DIRECTORY", "/var/lib/panel") + "/ssh_host_ed25519"
	b, err := os.ReadFile(path)
	if err != nil {
		_, k, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return nil, err
		}
		p, err := ssh.MarshalPrivateKey(k, "")
		if err != nil {
			return nil, err
		}
		b = pem.EncodeToMemory(p)
		if err := os.WriteFile(path, b, 0o600); err != nil {
			return nil, err
		}
	}
	return ssh.ParsePrivateKey(b)
}

type sshSite struct {
	site
	SSHHash  string `db:"ssh_hash"`
	Terminal bool
}

func (a *app) sshSite(ctx context.Context, domain string) (sshSite, error) {
	s, err := row[sshSite](ctx, a.db, `select s.*,u.username,is_off(u.id) or s.paused_by<>'' as off,u.disk_full,p.terminal from sites s join users u on u.id=s.user_id join plans p on p.id=u.plan_id where s.domain=$1`,
		strings.TrimPrefix(strings.ToLower(domain), "www."))
	if err == nil && (s.Off || !s.Terminal) {
		err = fmt.Errorf("SSH is off for this website")
	}
	return s, err
}

func (a *app) sshLoop() {
	k, err := hostKey()
	if err != nil {
		log.Printf("SSH for websites is off: %v", err)
		return
	}
	cfg := &ssh.ServerConfig{
		MaxAuthTries:  6,
		ServerVersion: "SSH-2.0-HostingPanel",
		PublicKeyCallback: func(c ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			s, err := a.sshSite(ctx, c.User())
			if err != nil {
				return nil, err
			}
			ks, err := rows[struct{ Name, Key string }](ctx, a.db, `select name,key from ssh_keys where site_id=$1`, s.ID)
			if err != nil {
				return nil, err
			}
			for _, x := range ks {
				if p, _, _, _, e := ssh.ParseAuthorizedKey([]byte(x.Key)); e == nil && subtle.ConstantTimeCompare(p.Marshal(), key.Marshal()) == 1 {
					return &ssh.Permissions{Extensions: map[string]string{"key": x.Key, "who": x.Name}}, nil
				}
			}
			return nil, fmt.Errorf("unknown key")
		},
		PasswordCallback: func(c ssh.ConnMetadata, pw []byte) (*ssh.Permissions, error) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			ip, _, _ := net.SplitHostPort(c.RemoteAddr().String())
			keys := []string{"ssh:" + ip, "user:ssh:" + strings.ToLower(c.User())}
			if a.limiter.blocked(keys...) {
				return nil, fmt.Errorf("too many attempts")
			}
			a.limiter.fail(keys...)
			s, err := a.sshSite(ctx, c.User())
			hash := dummyHash
			if err == nil && s.SSHHash != "" {
				hash = s.SSHHash
			}
			if !checkPassword(hash, string(pw)) || err != nil || s.SSHHash == "" {
				return nil, fmt.Errorf("wrong password")
			}
			a.limiter.forgive(keys...)
			return &ssh.Permissions{Extensions: map[string]string{"hash": s.SSHHash, "who": "password"}}, nil
		},
	}
	cfg.AddHostKey(k)
	addr := ":2222"
	if a.cfg.Laptop && a.cfg.WebPort == "" { // Docker opens the port on this computer only
		addr = "127.0.0.1:2222"
	}
	l, err := net.Listen("tcp", addr)
	if err != nil {
		log.Printf("SSH for websites is off: %v", err)
		return
	}
	slots := make(chan bool, 200)
	for {
		c, err := l.Accept()
		if err != nil {
			time.Sleep(100 * time.Millisecond)
			continue
		}
		select {
		case slots <- true:
			go func() { defer func() { <-slots }(); a.sshConn(c, cfg) }()
		default:
			c.Close()
		}
	}
}

func (a *app) sshConn(c net.Conn, cfg *ssh.ServerConfig) {
	defer c.Close()
	c.SetDeadline(time.Now().Add(30 * time.Second))
	conn, chans, reqs, err := ssh.NewServerConn(c, cfg)
	if err != nil {
		return
	}
	c.SetDeadline(time.Time{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s, err := a.sshSite(ctx, conn.User())
	if err != nil {
		return
	}
	hr, _ := http.NewRequest("SSH", "/", nil)
	hr.RemoteAddr = c.RemoteAddr().String()
	a.log(hr, s.Username, s.UserID, "Signed in over SSH", s.Domain+" with "+conn.Permissions.Extensions["who"], nil)
	go ssh.DiscardRequests(reqs)
	go func() { // turning SSH, the key or the website off also ends open connections
		for t := time.NewTicker(10 * time.Second); ; {
			select {
			case <-ctx.Done():
				t.Stop()
				return
			case <-t.C:
				x, err := a.sshSite(ctx, s.Domain)
				ok := err == nil && x.ID == s.ID
				if h := conn.Permissions.Extensions["hash"]; h != "" {
					ok = ok && x.SSHHash == h
				} else if ok {
					a.db.QueryRow(ctx, `select exists(select 1 from ssh_keys where site_id=$1 and key=$2)`, s.ID, conn.Permissions.Extensions["key"]).Scan(&ok)
				}
				if !ok {
					t.Stop()
					conn.Close()
					return
				}
			}
		}
	}()
	for nc := range chans {
		if nc.ChannelType() != "session" {
			nc.Reject(ssh.UnknownChannelType, "only shells, commands and files are allowed")
			continue
		}
		ch, rq, err := nc.Accept()
		if err != nil {
			return
		}
		go a.sshSession(ctx, s.site, ch, rq)
	}
}

func (a *app) sshSession(ctx context.Context, s site, ch ssh.Channel, reqs <-chan *ssh.Request) {
	defer ch.Close()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var cols, rows uint32 = 80, 24
	tty := false
	var shell *websocket.Conn // set once a shell with a screen runs
	var mu sync.Mutex
	size := func() {
		mu.Lock()
		defer mu.Unlock()
		if shell != nil {
			b, _ := json.Marshal(map[string]uint32{"rows": rows, "cols": cols})
			shell.Write(ctx, websocket.MessageText, b)
		}
	}
	started := false
	for r := range reqs {
		ok := false
		switch r.Type {
		case "pty-req":
			if n := binary.BigEndian.Uint32(append(r.Payload, 0, 0, 0, 0)); len(r.Payload) >= int(n)+12 {
				cols, rows = binary.BigEndian.Uint32(r.Payload[4+n:]), binary.BigEndian.Uint32(r.Payload[8+n:])
				tty, ok = true, true
			}
		case "window-change":
			if len(r.Payload) >= 8 {
				cols, rows = binary.BigEndian.Uint32(r.Payload), binary.BigEndian.Uint32(r.Payload[4:])
				size()
			}
			continue
		case "env":
			ok = true // accepted and ignored
		case "shell", "exec", "subsystem":
			if started {
				break
			}
			var p struct{ Value string }
			if r.Type != "shell" && ssh.Unmarshal(r.Payload, &p) != nil || r.Type == "subsystem" && p.Value != "sftp" {
				break
			}
			started, ok = true, true
			if r.WantReply {
				r.Reply(true, nil)
			}
			go func() {
				defer cancel()
				defer ch.Close()
				code := 1
				if r.Type == "shell" && tty {
					code = a.sshShell(ctx, s, ch, func(c *websocket.Conn) { mu.Lock(); shell = c; mu.Unlock(); size() })
				} else {
					cmd := p.Value
					switch r.Type {
					case "subsystem":
						cmd = "\x00sftp"
					case "shell":
						cmd = "sh"
					}
					code = a.sshExec(ctx, s, ch, cmd)
				}
				ch.SendRequest("exit-status", false, binary.BigEndian.AppendUint32(nil, uint32(code)))
			}()
			continue
		}
		if r.WantReply {
			r.Reply(ok, nil)
		}
	}
}

func (a *app) dialSite(ctx context.Context, what string, s site) (*websocket.Conn, error) {
	c, _, err := websocket.Dial(ctx, fmt.Sprintf("ws://agent/v1/%s?username=%s&site=%d", what, s.Username, s.ID), &websocket.DialOptions{HTTPClient: a.agent})
	if err == nil {
		c.SetReadLimit(1 << 20)
	}
	return c, err
}

func (a *app) sshShell(ctx context.Context, s site, ch ssh.Channel, ready func(*websocket.Conn)) int {
	c, err := a.dialSite(ctx, "terminal", s)
	if err != nil {
		io.WriteString(ch.Stderr(), "The website is not running.\r\n")
		return 1
	}
	defer c.CloseNow()
	ready(c)
	go func() {
		buf := make([]byte, 32<<10)
		for {
			n, err := ch.Read(buf)
			if n > 0 && c.Write(ctx, websocket.MessageBinary, buf[:n]) != nil || err != nil {
				return
			}
		}
	}()
	for {
		_, b, err := c.Read(ctx)
		if err != nil {
			return 0
		}
		if _, err := ch.Write(b); err != nil {
			return 1
		}
	}
}

func (a *app) sshExec(ctx context.Context, s site, ch ssh.Channel, cmd string) int {
	c, err := a.dialSite(ctx, "exec", s)
	if err != nil {
		io.WriteString(ch.Stderr(), "The website is not running.\n")
		return 1
	}
	defer c.CloseNow()
	if c.Write(ctx, websocket.MessageBinary, []byte(cmd)) != nil {
		return 1
	}
	go func() {
		buf := make([]byte, 32<<10+1)
		for {
			n, err := ch.Read(buf[1:])
			if n > 0 && c.Write(ctx, websocket.MessageBinary, buf[:n+1]) != nil {
				return
			}
			if err != nil {
				c.Write(ctx, websocket.MessageText, []byte("{}"))
				return
			}
		}
	}()
	for {
		t, b, err := c.Read(ctx)
		if err != nil {
			return 255
		}
		if t == websocket.MessageText {
			var e struct{ Exit int }
			json.Unmarshal(b, &e)
			return e.Exit
		}
		if len(b) < 2 {
			continue
		}
		var out io.Writer = ch
		if b[0] == 1 {
			out = ch.Stderr()
		}
		if _, err := out.Write(b[1:]); err != nil {
			return 255
		}
	}
}

/* ---- API ---- */

type sshKey struct {
	ID        int64     `json:"id"`
	Name      string    `json:"name"`
	Print     string    `json:"fingerprint" db:"-"`
	Key       string    `json:"-"`
	CreatedAt time.Time `json:"created_at"`
}

func (a *app) siteSSH(r *req) (any, error) {
	s, err := a.site(r, false)
	if err != nil {
		return nil, err
	}
	ks, err := rows[sshKey](r.Context(), a.db, `select id,name,key,created_at from ssh_keys where site_id=$1 order by id`, s.ID)
	for i := range ks {
		if p, _, _, _, e := ssh.ParseAuthorizedKey([]byte(ks[i].Key)); e == nil {
			ks[i].Print = ssh.FingerprintSHA256(p)
		}
	}
	var pw bool
	a.db.QueryRow(r.Context(), `select ssh_hash<>'' from sites where id=$1`, s.ID).Scan(&pw)
	return map[string]any{"keys": ks, "password": pw, "host": a.cfg.Host, "port": 2222, "username": s.Domain}, err
}

func (a *app) addSSHKey(r *req) (any, error) {
	s, err := a.site(r, true)
	if err != nil {
		return nil, err
	}
	if err := a.canTerminal(r.Context(), s.UserID); err != nil {
		return nil, err
	}
	var in struct{ Name, Key string }
	if err := r.body(&in); err != nil {
		return nil, err
	}
	p, comment, opts, _, err := ssh.ParseAuthorizedKey([]byte(strings.TrimSpace(in.Key)))
	if err != nil || len(opts) > 0 || strings.ContainsAny(strings.TrimSpace(in.Key), "\r\n") {
		return nil, bad("paste one public key, a line that starts with ssh-ed25519 or ssh-rsa")
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" {
		in.Name = comment
	}
	if in.Name == "" || len(in.Name) > 60 {
		return nil, bad("give the key a name of at most 60 letters")
	}
	r.detail = s.Domain + ": " + in.Name
	_, err = a.db.Exec(r.Context(), `insert into ssh_keys(site_id,name,key) values($1,$2,$3)`, s.ID, in.Name, strings.TrimSpace(string(ssh.MarshalAuthorizedKey(p))))
	return nil, err
}

func (a *app) deleteSSHKey(r *req) (any, error) {
	s, err := a.site(r, true)
	if err != nil {
		return nil, err
	}
	_, err = a.db.Exec(r.Context(), `delete from ssh_keys where id=$1 and site_id=$2`, r.id("key"), s.ID)
	return nil, err
}

// sshPassword makes a password, or switches password sign-in off.
func (a *app) sshPassword(r *req) (any, error) {
	s, err := a.site(r, true)
	if err != nil {
		return nil, err
	}
	var in struct{ On bool }
	if err := r.body(&in); err != nil {
		return nil, err
	}
	if !in.On {
		_, err := a.db.Exec(r.Context(), `update sites set ssh_hash='' where id=$1`, s.ID)
		return nil, err
	}
	if err := a.canTerminal(r.Context(), s.UserID); err != nil {
		return nil, err
	}
	pw := randSecret(24)
	_, err = a.db.Exec(r.Context(), `update sites set ssh_hash=$2 where id=$1`, s.ID, hashPassword(pw))
	return map[string]string{"password": pw}, err
}

func (a *app) canTerminal(ctx context.Context, userID int64) error {
	var ok bool
	if err := a.db.QueryRow(ctx, `select p.terminal from users u join plans p on p.id=u.plan_id where u.id=$1`, userID).Scan(&ok); err != nil {
		return err
	}
	if !ok {
		return bad("the terminal and SSH are not part of this package")
	}
	return nil
}

/* ---- web server settings of one website ---- */

func (a *app) confReady(r *req) (site, error) {
	s, err := a.site(r, true)
	if err != nil {
		return s, err
	}
	var ok bool
	if err := a.db.QueryRow(r.Context(), `select p.web_conf from users u join plans p on p.id=u.plan_id where u.id=$1`, s.UserID).Scan(&ok); err != nil {
		return s, err
	}
	if !ok {
		return s, bad("changing web server settings is not part of this package")
	}
	if s.Off {
		return s, bad("this website is off")
	}
	return s, nil
}

func (a *app) openConf(r *req) (any, error) {
	s, err := a.confReady(r)
	if err != nil {
		return nil, err
	}
	var out struct{ File string }
	if err := a.call(r.Context(), "conf.open", s.spec(), &out); err != nil {
		return nil, err
	}
	if err := a.call(r.Context(), "editor.start", s.spec(), nil); err != nil {
		return nil, err
	}
	return map[string]string{"url": a.editorTicket(s, r.sess, out.File), "file": out.File}, nil
}

func (a *app) saveConf(r *req) (any, error) {
	s, err := a.confReady(r)
	if err != nil {
		return nil, err
	}
	defer a.siteLock(s.ID)()
	var out struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	if err := a.call(r.Context(), "conf.save", s.spec(), &out); err != nil {
		return nil, err
	}
	if !out.OK {
		return nil, bad("%s", out.Error)
	}
	_, err = a.db.Exec(r.Context(), `update sites set custom_conf=true where id=$1`, s.ID)
	return nil, err
}

func (a *app) undoConf(r *req) (any, error) {
	s, err := a.confReady(r)
	if err != nil {
		return nil, err
	}
	defer a.siteLock(s.ID)()
	var out struct{ Custom bool }
	if err := a.call(r.Context(), "conf.undo", s.spec(), &out); err != nil {
		return nil, err
	}
	_, err = a.db.Exec(r.Context(), `update sites set custom_conf=$2 where id=$1`, s.ID, out.Custom)
	return map[string]bool{"custom": out.Custom}, err
}

/* ---- the whole server's terminal, for the owner ---- */

func (a *app) serverTerminal(w http.ResponseWriter, hr *http.Request) {
	me, sess, err := a.session(hr)
	if err != nil || me.Role != "admin" {
		http.Error(w, "not found", 404)
		return
	}
	front, err := websocket.Accept(w, hr, nil)
	if err != nil {
		return
	}
	defer front.CloseNow()
	ctx, cancel := context.WithCancel(hr.Context())
	defer cancel()
	wait, stop := context.WithTimeout(ctx, 2*time.Minute)
	_, b, err := front.Read(wait)
	stop()
	var in struct{ Code string }
	if err != nil || json.Unmarshal(b, &in) != nil {
		return
	}
	// the agent checks the code itself; this program cannot open the terminal alone
	back, res, err := websocket.Dial(ctx, "ws://agent/v1/shell?who="+me.Username, &websocket.DialOptions{HTTPClient: a.agent, HTTPHeader: http.Header{"X-Code": {in.Code}}})
	if err != nil {
		why := "the terminal could not start"
		if res != nil && res.Body != nil {
			if t, _ := io.ReadAll(io.LimitReader(res.Body, 100)); len(t) > 0 {
				why = strings.TrimSpace(string(t))
			}
		}
		a.log(hr, me.Username, 0, "Server terminal refused", "", fmt.Errorf("%s", why))
		front.Close(4003, why)
		return
	}
	defer back.CloseNow()
	a.log(hr, me.Username, 0, "Opened the server terminal", "", nil)
	a.join(ctx, cancel, front, back, func() bool { u, err := a.sessionUser(ctx, sess); return err == nil && u.Role == "admin" })
}

func (a *app) shellState(r *req) (any, error) {
	var out json.RawMessage
	return &out, a.call(r.Context(), "shell.state", struct{}{}, &out)
}
