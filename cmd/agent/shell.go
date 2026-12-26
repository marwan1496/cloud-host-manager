// Copyright (C) 2026 Marwan Shokry
// SPDX-License-Identifier: AGPL-3.0-only. Additional terms: see NOTICE

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/creack/pty"

	"hostpanel/internal/totp"
)

const (
	logDir   = "/var/log/panel"
	shellKey = "/etc/panel/server-terminal.key"
)

/* The whole-server terminal gives full control, so the panel alone cannot open
   it. The agent checks a code that only the owner's phone can make. The key
   for it is made by the command "panel terminal on", run over SSH, and is
   never sent to the panel. */

var shellGuard struct {
	sync.Mutex
	last  int64
	fails []time.Time
}

func shellOpen(code string) error {
	key, err := os.ReadFile(shellKey)
	if err != nil {
		return fmt.Errorf("the server terminal is off; run \"panel terminal on\" on the server to use it")
	}
	g := &shellGuard
	g.Lock()
	defer g.Unlock()
	for len(g.fails) > 0 && time.Since(g.fails[0]) > 15*time.Minute {
		g.fails = g.fails[1:]
	}
	if len(g.fails) >= 5 {
		return fmt.Errorf("too many wrong codes; try again in 15 minutes")
	}
	step, ok := totp.Match(strings.TrimSpace(string(key)), code)
	if !ok || step <= g.last {
		g.fails = append(g.fails, time.Now())
		return fmt.Errorf("that code is not right, or it was used already")
	}
	g.last = step
	return nil
}

func shellState(context.Context, struct{}) (any, error) {
	_, err := os.Stat(shellKey)
	list := []map[string]any{}
	files, _ := filepath.Glob(logDir + "/terminal/*.log")
	for i := len(files) - 1; i >= 0 && len(list) < 50; i-- {
		if st, e := os.Stat(files[i]); e == nil {
			list = append(list, map[string]any{"name": filepath.Base(files[i]), "bytes": st.Size(), "at": st.ModTime()})
		}
	}
	return map[string]any{"on": err == nil, "records": list}, nil
}

var reActor = regexp.MustCompile(`^[a-z][a-z0-9]{2,15}$`)

func serverShell(w http.ResponseWriter, r *http.Request) {
	who := r.URL.Query().Get("who")
	if !reActor.MatchString(who) {
		http.Error(w, "unknown user", 400)
		return
	}
	if err := shellOpen(r.Header.Get("X-Code")); err != nil {
		http.Error(w, err.Error(), 403)
		return
	}
	os.MkdirAll(logDir+"/terminal", 0o700)
	rec, err := os.OpenFile(fmt.Sprintf("%s/terminal/%s-%s.log", logDir, time.Now().Format("20060102-150405"), who), os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o600)
	if err != nil {
		http.Error(w, "the terminal could not be recorded, so it was not opened", 500)
		return
	}
	defer rec.Close()
	c, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer c.CloseNow()
	c.SetReadLimit(1 << 20)
	ctx, cancel := context.WithTimeout(r.Context(), 4*time.Hour)
	defer cancel()
	// its own scope, so a restart of the agent or a stray job does not mix with it
	cmd := exec.CommandContext(ctx, "systemd-run", "--scope", "--quiet", "--collect", "bash", "-l")
	cmd.Dir = "/root"
	cmd.Env = []string{"TERM=xterm-256color", "HOME=/root", "USER=root", "LOGNAME=root", "SHELL=/bin/bash", "LANG=C.UTF-8", "PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin", "HISTTIMEFORMAT=%F %T "}
	f, err := pty.StartWithSize(cmd, &pty.Winsize{Rows: 24, Cols: 80})
	if err != nil {
		c.Close(websocket.StatusInternalError, "could not open the terminal")
		return
	}
	defer func() { f.Close(); cmd.Process.Kill(); cmd.Wait() }()
	fmt.Fprintf(rec, "opened by %s at %s\n", who, time.Now().Format(time.RFC3339))
	go func() {
		defer cancel()
		buf := make([]byte, 32<<10)
		for {
			n, err := f.Read(buf)
			if n > 0 {
				rec.Write(buf[:n])
				if c.Write(ctx, websocket.MessageBinary, buf[:n]) != nil {
					return
				}
			}
			if err != nil {
				c.Close(websocket.StatusNormalClosure, "the terminal was closed")
				return
			}
		}
	}()
	for {
		t, b, err := c.Read(ctx)
		if err != nil {
			return
		}
		if t == websocket.MessageBinary {
			if _, err := f.Write(b); err != nil {
				return
			}
			continue
		}
		var size struct{ Rows, Cols uint16 }
		if json.Unmarshal(b, &size) == nil && size.Rows > 0 && size.Cols > 0 {
			pty.Setsize(f, &pty.Winsize{Rows: size.Rows, Cols: size.Cols})
		}
	}
}
