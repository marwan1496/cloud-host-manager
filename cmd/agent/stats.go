// Copyright (C) 2026 Marwan Shokry
// SPDX-License-Identifier: AGPL-3.0-only. Additional terms: see NOTICE

package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"hostpanel/internal/spec"
)

/* ---- visits ----
   The server's web server writes one line for each request to one file:
   site id, seconds, milliseconds taken, bytes, status, cache, visitor's
   address, method, path, referrer and browser, separated by tabs. */

const accessLog = logDir + "/access.log"

type hit struct {
	Site    int64  `json:"site"`
	At      int64  `json:"at"`
	MS      int64  `json:"ms"`
	Bytes   int64  `json:"bytes"`
	Status  int    `json:"status"`
	Cached  bool   `json:"cached"`
	IP      string `json:"ip"`
	Path    string `json:"path"`
	Referer string `json:"referer"`
	Agent   string `json:"agent"`
}

var statsMu sync.Mutex

// statsCollect returns the lines written since the last call, at most 20,000,
// and says whether there are more.
func statsCollect(context.Context, struct{}) (any, error) {
	statsMu.Lock()
	defer statsMu.Unlock()
	hits := []hit{}
	f, err := os.OpenFile(accessLog, os.O_RDWR, 0)
	if errors.Is(err, os.ErrNotExist) {
		return map[string]any{"hits": hits, "more": false}, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	mark := stateDir + "/access.offset"
	var off int64
	if b, err := os.ReadFile(mark); err == nil {
		fmt.Sscan(string(b), &off)
	}
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if off > st.Size() {
		off = 0
	}
	f.Seek(off, io.SeekStart)
	r := bufio.NewReaderSize(f, 1<<20)
	more := false
	for {
		l, err := r.ReadString('\n')
		if err != nil {
			break // a half-written line waits for the next call
		}
		off += int64(len(l))
		if h, ok := parseHit(strings.TrimRight(l, "\n")); ok {
			hits = append(hits, h)
		}
		if len(hits) >= 20000 {
			more = true
			break
		}
	}
	if !more && off > 64<<20 { // both web servers append, so emptying the file is safe
		if f.Truncate(0) == nil {
			off = 0
		}
	}
	return map[string]any{"hits": hits, "more": more}, writeFile(mark, strconv.FormatInt(off, 10), 0o600)
}

func parseHit(l string) (hit, bool) {
	p := strings.Split(l, "\t")
	if len(p) < 11 {
		return hit{}, false
	}
	var h hit
	h.Site, _ = strconv.ParseInt(p[0], 10, 64)
	sec, _ := strconv.ParseFloat(p[1], 64)
	h.At = int64(sec)
	ms, _ := strconv.ParseFloat(p[2], 64)
	if onApache() {
		ms /= 1000 // Apache writes microseconds, Nginx seconds
	} else {
		ms *= 1000
	}
	h.MS = int64(ms)
	h.Bytes, _ = strconv.ParseInt(p[3], 10, 64)
	h.Status, _ = strconv.Atoi(p[4])
	h.Cached = strings.Contains(strings.ToUpper(p[5]), "HIT")
	h.IP = p[6]
	h.Path, _, _ = strings.Cut(p[8], "?")
	if u, err := url.Parse(p[9]); err == nil {
		h.Referer = u.Hostname()
	}
	h.Agent = p[10]
	cut := func(s string, n int) string {
		if len(s) > n {
			s = s[:n]
		}
		return strings.ToValidUTF8(s, "?")
	}
	h.Path, h.Referer, h.Agent = cut(h.Path, 200), cut(h.Referer, 200), cut(h.Agent, 200)
	return h, h.Site > 0 && h.At > 0 && h.Status > 0
}

/* ---- storage ---- */

type usageReq struct {
	Users   []string `json:"users"`
	Domains []string `json:"domains"`
}

func (u usageReq) Validate() error {
	for _, d := range u.Domains {
		if !spec.Domain(d) {
			return errors.New("invalid domain name")
		}
	}
	for _, n := range u.Users {
		if !spec.Username(n) {
			return errors.New("invalid username")
		}
	}
	return nil
}

// usageAll measures the files of accounts and the mail of domains.
func usageAll(ctx context.Context, in usageReq) (any, error) {
	size := func(dirs []string) map[string]int64 {
		out := map[string]int64{}
		var have []string
		for _, d := range dirs {
			if _, err := os.Stat(d); err == nil {
				have = append(have, d)
			}
		}
		for len(have) > 0 {
			n := min(200, len(have))
			b, _ := exec.CommandContext(ctx, "nice", append([]string{"-n", "15", "du", "-sB1", "--"}, have[:n]...)...).Output() // files that vanish meanwhile are fine
			for _, l := range strings.Split(string(b), "\n") {
				if v, d, ok := strings.Cut(l, "\t"); ok {
					x, _ := strconv.ParseInt(v, 10, 64)
					out[filepath.Base(d)] = x
				}
			}
			have = have[n:]
		}
		return out
	}
	dirs := func(root string, names []string) []string {
		var l []string
		for _, n := range names {
			l = append(l, filepath.Join(root, n))
		}
		return l
	}
	dbs, err := databaseSizes(ctx)
	if err != nil {
		return nil, err
	}
	return map[string]any{"users": size(dirs(dataRoot, in.Users)), "domains": size(dirs("/var/vmail", in.Domains)), "databases": dbs}, nil
}

// setQuota is the hard limit of the file system. It works where the installer
// could turn quotas on; elsewhere the panel's own measuring does the work.
func setQuota(ctx context.Context, user string, mb int) {
	if _, err := os.Stat("/etc/panel/quota-on"); err != nil {
		return
	}
	k := strconv.Itoa(mb * 1024)
	run(ctx, "", "setquota", "-u", user, k, k, "0", "0", "/")
}

/* ---- the mail server's queue and log ---- */

type queued struct {
	ID         string   `json:"id"`
	Queue      string   `json:"queue"`
	At         int64    `json:"at"`
	Bytes      int64    `json:"bytes"`
	Sender     string   `json:"sender"`
	Recipients []string `json:"recipients"`
	Reason     string   `json:"reason"`
}

func mailQueue(ctx context.Context, _ struct{}) (any, error) {
	list, total, err := readQueue(ctx, 200)
	return map[string]any{"messages": list, "total": total}, err
}

// readQueue lists the first messages that wait, and counts all of them.
func readQueue(ctx context.Context, most int) ([]queued, int, error) {
	b, err := exec.CommandContext(ctx, "postqueue", "-j").Output()
	if err != nil {
		return nil, 0, err
	}
	list := []queued{}
	total := 0
	for d := json.NewDecoder(strings.NewReader(string(b))); ; {
		var m struct {
			Name       string `json:"queue_name"`
			ID         string `json:"queue_id"`
			At         int64  `json:"arrival_time"`
			Size       int64  `json:"message_size"`
			Sender     string `json:"sender"`
			Recipients []struct {
				Address string `json:"address"`
				Delay   string `json:"delay_reason"`
			} `json:"recipients"`
		}
		if d.Decode(&m) != nil {
			break
		}
		total++
		if len(list) == most {
			continue
		}
		q := queued{ID: m.ID, Queue: m.Name, At: m.At, Bytes: m.Size, Sender: m.Sender}
		for _, r := range m.Recipients {
			if len(q.Recipients) < 10 {
				q.Recipients = append(q.Recipients, r.Address)
			}
			if q.Reason == "" {
				q.Reason = r.Delay
			}
		}
		list = append(list, q)
	}
	return list, total, nil
}

type unqueueReq struct {
	ID     string `json:"id"`     // one message
	Sender string `json:"sender"` // or everything one address sent
	Retry  bool   `json:"retry"`
}

var reQueueID = regexp.MustCompile(`^[0-9A-Za-z]{6,40}$`)

func (u unqueueReq) Validate() error {
	if u.Retry || reQueueID.MatchString(u.ID) || u.ID == "" && spec.Email(u.Sender) {
		return nil
	}
	return errors.New("choose a message")
}

func mailUnqueue(ctx context.Context, u unqueueReq) (any, error) {
	if u.Retry {
		_, err := run(ctx, "", "postqueue", "-f")
		return nil, err
	}
	if u.ID != "" {
		_, err := run(ctx, "", "postsuper", "-d", u.ID)
		return nil, err
	}
	q, _, err := readQueue(ctx, 1000000)
	if err != nil {
		return nil, err
	}
	var ids strings.Builder
	n := 0
	for _, m := range q {
		if strings.EqualFold(m.Sender, u.Sender) {
			ids.WriteString(m.ID + "\n")
			n++
		}
	}
	if n > 0 {
		_, err = run(ctx, ids.String(), "postsuper", "-d", "-")
	}
	return map[string]int{"deleted": n}, err
}

type mailLogReq struct {
	Address string `json:"address"`
}

func (m mailLogReq) Validate() error {
	if m.Address != "" && !spec.Email(m.Address) && !spec.Domain(m.Address) {
		return errors.New("enter an email address or a domain")
	}
	return nil
}

type delivery struct {
	At     string `json:"at"`
	To     string `json:"to"`
	From   string `json:"from"`
	Status string `json:"status"`
	Reason string `json:"reason"`
}

var (
	reFrom   = regexp.MustCompile(`postfix/qmgr\[\d+\]: (\w+): from=<([^>]*)>`)
	reTo     = regexp.MustCompile(`: (\w+): to=<([^>]*)>.* status=(\w+) \((.*)\)$`)
	reReject = regexp.MustCompile(`: NOQUEUE: reject: \w+ from \S+: (.*?); from=<([^>]*)> to=<([^>]*)>`)
)

// mailLog lists the last deliveries of two days, newest first.
func mailLog(ctx context.Context, in mailLogReq) (any, error) {
	c := exec.CommandContext(ctx, "journalctl", "-q", "--no-pager", "-o", "short-iso", "--since", "-2days", "-t", "postfix/qmgr", "-t", "postfix/lmtp", "-t", "postfix/smtp", "-t", "postfix/error", "-t", "postfix/smtpd", "-t", "postfix/submission/smtpd", "-t", "postfix/smtps/smtpd", "-n", "50000")
	b, err := c.Output()
	if err != nil {
		return nil, err
	}
	from := map[string]string{}
	var all []delivery
	want := strings.ToLower(in.Address)
	keep := func(d delivery) {
		if want == "" || strings.HasSuffix(strings.ToLower(d.From), want) || strings.HasSuffix(strings.ToLower(d.To), want) {
			all = append(all, d)
		}
	}
	for _, l := range strings.Split(string(b), "\n") {
		at, _, _ := strings.Cut(l, " ")
		if m := reFrom.FindStringSubmatch(l); m != nil {
			from[m[1]] = m[2]
		} else if m := reTo.FindStringSubmatch(l); m != nil {
			keep(delivery{at, m[2], from[m[1]], m[3], m[4]})
		} else if m := reReject.FindStringSubmatch(l); m != nil {
			keep(delivery{at, m[3], m[2], "refused", m[1]})
		}
	}
	out := []delivery{}
	for i := len(all) - 1; i >= 0 && len(out) < 200; i-- {
		out = append(out, all[i])
	}
	return out, nil
}

/* ---- counters for monitoring ---- */

func counters(s *spec.Status) {
	if b, err := os.ReadFile("/proc/stat"); err == nil {
		f := strings.Fields(strings.SplitN(string(b), "\n", 2)[0])
		for i, x := range f[1:] {
			if i > 7 { // guest time is already in user time
				break
			}
			v, _ := strconv.ParseUint(x, 10, 64)
			s.CPUAll += v
			if i != 3 && i != 4 { // not idle, not waiting for the disk
				s.CPUBusy += v
			}
		}
	}
	if b, err := os.ReadFile("/proc/net/dev"); err == nil {
		for _, l := range strings.Split(string(b), "\n") {
			n, rest, ok := strings.Cut(strings.TrimSpace(l), ":")
			f := strings.Fields(rest)
			if !ok || len(f) < 9 || n == "lo" || strings.HasPrefix(n, "podman") || strings.HasPrefix(n, "veth") {
				continue
			}
			in, _ := strconv.ParseUint(f[0], 10, 64)
			out, _ := strconv.ParseUint(f[8], 10, 64)
			s.NetIn += in
			s.NetOut += out
		}
	}
}

// certDays is how long a website's certificate still works, or -1 without one.
func certDays(ctx context.Context, s spec.Site) int {
	out, err := run(ctx, "", "openssl", "x509", "-noout", "-enddate", "-in", certDir(s)+"/fullchain.pem")
	if err != nil {
		return -1
	}
	_, v, _ := strings.Cut(strings.TrimSpace(out), "=")
	t, err := time.Parse("Jan _2 15:04:05 2006 MST", v)
	if err != nil {
		return -1
	}
	return int(time.Until(t).Hours() / 24)
}
