// Copyright (C) 2026 Marwan Shokry
// SPDX-License-Identifier: AGPL-3.0-only. Additional terms: see NOTICE

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	"hostpanel/internal/spec"
)

// mounted into every website container as /panel-sftp
const sftpServer = "/usr/local/lib/panel/panel-sftp"

// execSite runs one command in a website's container, as the customer, without
// a screen. SSH uses it for commands and for file transfer. The first message
// is the command; after that, the first byte of each message says which stream
// it belongs to: 0 input or output, 1 errors.
func execSite(w http.ResponseWriter, r *http.Request) {
	name := r.URL.Query().Get("username")
	id, _ := strconv.ParseInt(r.URL.Query().Get("site"), 10, 64)
	uid, gid, err := lookup(name)
	if err != nil || id <= 0 {
		http.Error(w, "unknown site", 404)
		return
	}
	c, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer c.CloseNow()
	c.SetReadLimit(1 << 20)
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	_, first, err := c.Read(ctx)
	if err != nil {
		return
	}
	args := []string{"exec", "-i", "--user", fmt.Sprintf("%d:%d", uid, gid), "--workdir", "/site", spec.Site{Username: name, ID: id}.Unit()}
	if string(first) == "\x00sftp" {
		args = append(args, "/panel-sftp")
	} else {
		args = append(args, "sh", "-c", string(first))
	}
	cmd := exec.CommandContext(ctx, "podman", args...)
	in, _ := cmd.StdinPipe()
	out, _ := cmd.StdoutPipe()
	errs, _ := cmd.StderrPipe()
	if err := cmd.Start(); err != nil {
		c.Close(websocket.StatusInternalError, "could not start the command")
		return
	}
	go func() {
		defer in.Close()
		for {
			t, b, err := c.Read(ctx)
			if err != nil {
				cancel()
				return
			}
			if t == websocket.MessageText { // the other side has no more input
				in.Close()
				continue
			}
			if len(b) > 1 {
				in.Write(b[1:])
			}
		}
	}()
	var wg sync.WaitGroup
	for i, src := range []io.Reader{out, errs} {
		wg.Go(func() {
			buf := make([]byte, 32<<10+1)
			buf[0] = byte(i)
			for {
				n, err := src.Read(buf[1:])
				if n > 0 && c.Write(ctx, websocket.MessageBinary, buf[:n+1]) != nil {
					cancel()
					return
				}
				if err != nil {
					return
				}
			}
		})
	}
	wg.Wait()
	code := 0
	if err := cmd.Wait(); err != nil {
		code = 255
		var ee *exec.ExitError
		if errors.As(err, &ee) && ee.ExitCode() >= 0 {
			code = ee.ExitCode()
		}
	}
	b, _ := json.Marshal(map[string]int{"exit": code})
	c.Write(ctx, websocket.MessageText, b)
	c.Close(websocket.StatusNormalClosure, "")
}

type jobReq struct {
	Site    spec.Site `json:"site"`
	Command string    `json:"command"`
}

func (j jobReq) Validate() error {
	if j.Command == "" || len(j.Command) > 2000 || strings.ContainsRune(j.Command, 0) {
		return errors.New("enter a command")
	}
	return j.Site.Validate()
}

// jobRun runs one scheduled job in the website's container, for nine minutes
// at most, and returns the end of what it printed.
func jobRun(ctx context.Context, j jobReq) (any, error) {
	uid, gid, err := lookup(j.Site.Username)
	if err != nil {
		return nil, err
	}
	start := time.Now()
	cmd := exec.CommandContext(ctx, "podman", "exec", "--user", fmt.Sprintf("%d:%d", uid, gid), "--workdir", "/site", j.Site.Unit(), "timeout", "540", "sh", "-c", j.Command)
	t := &tailWriter{max: 16 << 10}
	cmd.Stdout, cmd.Stderr = t, t
	code := 0
	if err := cmd.Run(); err != nil {
		code = 255
		var ee *exec.ExitError
		if errors.As(err, &ee) && ee.ExitCode() >= 0 {
			code = ee.ExitCode()
		}
	}
	out := strings.ToValidUTF8(string(t.b), "?")
	if code == 124 || code == 143 {
		out += "\nstopped: it ran for more than 9 minutes"
	}
	return map[string]any{"exit": code, "output": strings.ReplaceAll(out, "\x00", ""), "ms": time.Since(start).Milliseconds()}, nil
}

type tailWriter struct {
	mu  sync.Mutex
	b   []byte
	max int
}

func (t *tailWriter) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.b = append(t.b, p...)
	if len(t.b) > t.max {
		t.b = append([]byte(nil), t.b[len(t.b)-t.max:]...)
	}
	return len(p), nil
}
