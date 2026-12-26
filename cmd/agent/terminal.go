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
	"strconv"

	"github.com/coder/websocket"
	"github.com/creack/pty"

	"hostpanel/internal/spec"
)

// terminal opens a shell inside the site's own container, as the customer's
// user. It cannot reach the server or other customers.
func terminal(w http.ResponseWriter, r *http.Request) {
	name := r.URL.Query().Get("username")
	id, _ := strconv.ParseInt(r.URL.Query().Get("site"), 10, 64)
	uid, gid, err := lookup(name)
	if err != nil || id <= 0 {
		http.Error(w, "unknown site", 404)
		return
	}
	unit := spec.Site{Username: name, ID: id}.Unit()
	c, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer c.CloseNow()
	c.SetReadLimit(1 << 20)
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	cmd := exec.CommandContext(ctx, "podman", "exec", "-it", "--user", fmt.Sprintf("%d:%d", uid, gid), "--workdir", "/site",
		"--env", "TERM=xterm-256color", "--env", `PS1=\w \$ `, unit, "/bin/sh", "-c", "command -v bash >/dev/null && exec bash --norc; exec sh")
	cmd.Env = append(os.Environ(), "TERM=xterm-256color")
	f, err := pty.StartWithSize(cmd, &pty.Winsize{Rows: 24, Cols: 80})
	if err != nil {
		c.Close(websocket.StatusInternalError, "could not open the terminal")
		return
	}
	defer func() { f.Close(); cmd.Process.Kill(); cmd.Wait() }()

	go func() {
		defer cancel()
		buf := make([]byte, 32<<10)
		for {
			n, err := f.Read(buf)
			if n > 0 && c.Write(ctx, websocket.MessageBinary, buf[:n]) != nil {
				return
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
