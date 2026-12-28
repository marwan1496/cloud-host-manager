// Copyright (C) 2026 Marwan Shokry
// SPDX-License-Identifier: AGPL-3.0-only. Additional terms: see NOTICE

// Package spec holds the types the panel sends to the agent, and their checks.
// The agent validates everything again: it never trusts the panel.
package spec

import (
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"strings"
	"time"
)

var (
	reUser    = regexp.MustCompile(`^[a-z][a-z0-9]{2,15}$`)
	reLabel   = `[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?`
	reDomain  = regexp.MustCompile(`^(` + reLabel + `\.)+[a-z][a-z0-9-]{0,61}[a-z0-9]$`)
	reLocal   = regexp.MustCompile(`^[a-z0-9]([a-z0-9._+-]{0,62}[a-z0-9])?$`)
	reDB      = regexp.MustCompile(`^[a-z][a-z0-9]{2,15}_[a-z0-9]{1,24}$`)
	reSecret  = regexp.MustCompile(`^[A-Za-z0-9]{16,64}$`)
	reHash    = regexp.MustCompile(`^\$2[aby]\$[0-9]{2}\$[./A-Za-z0-9]{53}$`)
	reBuild   = regexp.MustCompile(`^[0-9]{1,3}(\.[0-9]{1,3}){1,2}-[0-9a-f]{8}$`)
	reVersion = regexp.MustCompile(`^[0-9]{1,3}(\.[0-9]{1,3})?$`)
	reEmail   = regexp.MustCompile(`^[A-Za-z0-9._%+-]{1,64}@[A-Za-z0-9.-]{3,253}$`)
)

// MailHash accepts the panel's own bcrypt and the SHA-crypt of other panels.
func MailHash(s string) bool { return reHash.MatchString(s) || reShaCrypt.MatchString(s) }

var reShaCrypt = regexp.MustCompile(`^(\$6\$(rounds=[0-9]{4,9}\$)?[./A-Za-z0-9]{1,16}\$[./A-Za-z0-9]{86}|\$5\$(rounds=[0-9]{4,9}\$)?[./A-Za-z0-9]{1,16}\$[./A-Za-z0-9]{43})$`)

func Build(s string) bool    { return reBuild.MatchString(s) }
func Version(s string) bool  { return reVersion.MatchString(s) }
func Username(s string) bool { return reUser.MatchString(s) }
func Domain(s string) bool   { return len(s) <= 253 && reDomain.MatchString(s) }
func Local(s string) bool    { return reLocal.MatchString(s) && !strings.Contains(s, "..") }
func DBName(s string) bool   { return reDB.MatchString(s) }
func Secret(s string) bool   { return reSecret.MatchString(s) }
func Email(s string) bool    { return reEmail.MatchString(s) }

// Account is a hosting customer: one Linux user, one network, one resource slice.
type Account struct {
	Username  string `json:"username"`
	MemMB     int    `json:"mem_mb"`
	CPUPct    int    `json:"cpu_pct"`
	Suspended bool   `json:"suspended"`

	Disk    DiskLimit `json:"disk"`
	Storage Storage   `json:"storage"`
}

// DiskLimit is the speed an account may use, in MB and operations a second.
// 0 is no limit.
type DiskLimit struct {
	ReadMB   int `json:"read_mb"`
	WriteMB  int `json:"write_mb"`
	ReadOps  int `json:"read_ops"`
	WriteOps int `json:"write_ops"`
}

func (d DiskLimit) Validate() error {
	if min(d.ReadMB, d.WriteMB, d.ReadOps, d.WriteOps) < 0 || max(d.ReadMB, d.WriteMB) > 1000000 || max(d.ReadOps, d.WriteOps) > 100000000 {
		return errors.New("invalid disk speed")
	}
	return nil
}

// DiskSpeed is what the server's disk reached when it was measured.
type DiskSpeed struct {
	DiskLimit
	CPUs   int        `json:"cpus"`
	Limits bool       `json:"limits"` // this server can limit the speed
	At     *time.Time `json:"at"`     // empty before the first measurement
}

// Storage is the space of an account. Its files and its databases share it.
type Storage struct {
	Username    string `json:"username"`
	LimitMB     int    `json:"limit_mb"` // 0 is no limit
	DatabasesMB int    `json:"databases_mb"`
	Full        bool   `json:"full"`
}

// FilesMB is what is left for files. It is never 0, which would mean no limit.
func (s Storage) FilesMB() int {
	if s.LimitMB == 0 {
		return 0
	}
	return max(1, s.LimitMB-s.DatabasesMB)
}

func (s Storage) Validate() error {
	if !Username(s.Username) {
		return errors.New("invalid username")
	}
	if min(s.LimitMB, s.DatabasesMB) < 0 || s.LimitMB > 1<<30 {
		return errors.New("invalid storage limit")
	}
	return nil
}

func (a Account) Validate() error {
	if !Username(a.Username) {
		return errors.New("invalid username")
	}
	if a.MemMB < 128 || a.MemMB > 1<<20 {
		return errors.New("memory limit must be 128 MB or more")
	}
	if a.CPUPct < 10 || a.CPUPct > 12800 {
		return errors.New("CPU limit must be 10% or more")
	}
	if a.Storage.Username != a.Username {
		return errors.New("invalid username")
	}
	if err := a.Disk.Validate(); err != nil {
		return err
	}
	return a.Storage.Validate()
}

// Site is one website, running in its own container.
type Site struct {
	Username   string   `json:"username"`
	ID         int64    `json:"id"`
	Domain     string   `json:"domain"`
	Kind       string   `json:"kind"`
	Port       int      `json:"port"`
	EditorPort int      `json:"editor_port"`
	Build      string   `json:"build"` // the exact release it runs on, such as 8.4.29-1a2b3c4d
	Suspended  bool     `json:"suspended"`
	ReadOnly   bool     `json:"read_only"` // the package's storage is full
	Custom     bool     `json:"custom"`    // uses the customer's own web server settings
	Redis      bool     `json:"redis"`     // a Redis-type cache of its own
	Workers    []Worker `json:"workers"`   // commands that always run
	Staging    bool     `json:"staging"`   // a copy: search engines are asked to stay away
	Cache      int      `json:"cache"`     // page cache: 0 is off, a new number empties it
}

var Kinds = map[string]bool{"n8n": true, "wordpress": true, "laravel": true, "php": true, "node": true, "python": true, "static": true}

func (s Site) Validate() error {
	switch {
	case !Username(s.Username):
		return errors.New("invalid username")
	case s.ID <= 0:
		return errors.New("invalid site id")
	case !Domain(s.Domain):
		return errors.New("invalid domain name")
	case !Kinds[s.Kind]:
		return errors.New("unknown site type")
	case s.Port < 20000 || s.Port > 29999 || s.EditorPort < 30000 || s.EditorPort > 39999:
		return errors.New("port out of range")
	case s.Build != "" && !Build(s.Build):
		return errors.New("invalid software version")
	}
	for _, w := range s.Workers {
		if w.ID <= 0 || w.Command == "" || len(w.Command) > 2000 || strings.ContainsRune(w.Command, 0) || Lang(s.Kind, false) == "" {
			return errors.New("invalid background worker")
		}
	}
	return nil
}

// Worker is a command that always runs beside a website, such as a queue.
type Worker struct {
	ID      int64  `json:"id"`
	Command string `json:"command"`
}

// Lang is the software a website type runs on, or empty when it has no
// version to choose.
func Lang(kind string, apache bool) string {
	switch kind {
	case "node", "python":
		return kind
	case "n8n":
		return ""
	case "static":
		if !apache {
			return ""
		}
	}
	return "php"
}

func (s Site) Unit() string { return fmt.Sprintf("panel-%s-%d", s.Username, s.ID) }

// Runtime is one version of PHP, Node.js or Python, such as php 8.4.
type Runtime struct {
	Lang    string `json:"lang"`
	Version string `json:"version"`
}

var Langs = map[string]bool{"php": true, "node": true, "python": true}

func (r Runtime) Validate() error {
	if !Langs[r.Lang] || !Version(r.Version) {
		return errors.New("unknown software version")
	}
	return nil
}

// Keep lists the builds of each language that are still needed.
type Keep map[string][]string

func (k Keep) Validate() error {
	for lang, builds := range k {
		for _, b := range builds {
			if !Langs[lang] || !Build(b) {
				return errors.New("unknown software version")
			}
		}
	}
	return nil
}

type WordPress struct {
	Site       Site   `json:"site"`
	DBName     string `json:"db_name"`
	DBPassword string `json:"db_password"`
	Title      string `json:"title"`
	AdminUser  string `json:"admin_user"`
	AdminPass  string `json:"admin_pass"`
	AdminEmail string `json:"admin_email"`
}

func (w WordPress) Validate() error {
	if err := w.Site.Validate(); err != nil {
		return err
	}
	if !DBName(w.DBName) || !strings.HasPrefix(w.DBName, w.Site.Username+"_") || !Secret(w.DBPassword) ||
		!Username(w.AdminUser) || !Secret(w.AdminPass) || !Email(w.AdminEmail) || len(w.Title) > 100 {
		return errors.New("invalid WordPress settings")
	}
	return nil
}

type Laravel struct {
	Site       Site   `json:"site"`
	DBName     string `json:"db_name"`
	DBPassword string `json:"db_password"`
}

func (l Laravel) Validate() error {
	if err := l.Site.Validate(); err != nil {
		return err
	}
	if !DBName(l.DBName) || !strings.HasPrefix(l.DBName, l.Site.Username+"_") || !Secret(l.DBPassword) {
		return errors.New("invalid Laravel settings")
	}
	return nil
}

// DBKinds are the database types: MariaDB, PostgreSQL and FerretDB, which
// speaks MongoDB's language.
var DBKinds = map[string]bool{"mysql": true, "postgres": true, "mongo": true}

type Database struct {
	Username string `json:"username"`
	Kind     string `json:"kind"`
	Name     string `json:"name"`
	Password string `json:"password"`
}

// Tool is a database tool opened for one customer, already signed in.
type Tool struct {
	Username  string   `json:"username"`
	Kind      string   `json:"kind"`
	Port      int      `json:"port"`
	Databases []string `json:"databases"`
	Base      string   `json:"base"` // its public address
}

var reBase = regexp.MustCompile(`^https://[a-z0-9.-]+:[0-9]+/(mysql|postgres|mongo)/$`)

func (t Tool) Validate() error {
	if !Username(t.Username) || !DBKinds[t.Kind] || t.Port < 10000 || t.Port > 19999 || t.Base != "" && !reBase.MatchString(t.Base) {
		return errors.New("invalid database tool")
	}
	for _, d := range t.Databases {
		if !DBName(d) || !strings.HasPrefix(d, t.Username+"_") {
			return errors.New("invalid database name")
		}
	}
	return nil
}

func (d Database) Validate() error {
	if !Username(d.Username) || !DBName(d.Name) || !strings.HasPrefix(d.Name, d.Username+"_") || d.Name == d.Username+"_panel" || !DBKinds[d.Kind] {
		return errors.New("invalid database name")
	}
	if d.Password != "" && !Secret(d.Password) {
		return errors.New("invalid database password")
	}
	return nil
}

type Mailbox struct {
	Address string `json:"address"`
	Hash    string `json:"hash"`
	QuotaMB int    `json:"quota_mb"`
	Active  bool   `json:"active"`
}

// Mail is the full mail state of the server. The agent replaces its files with it.
type Mail struct {
	Domains   []string  `json:"domains"`
	Mailboxes []Mailbox `json:"mailboxes"`
}

func (m Mail) Validate() error {
	ok := map[string]bool{}
	for _, d := range m.Domains {
		if !Domain(d) {
			return fmt.Errorf("invalid mail domain %q", d)
		}
		ok[d] = true
	}
	for _, b := range m.Mailboxes {
		local, domain, _ := strings.Cut(b.Address, "@")
		if !Local(local) || !ok[domain] || !MailHash(b.Hash) || b.QuotaMB < 1 || b.QuotaMB > 1<<20 {
			return fmt.Errorf("invalid mailbox %q", b.Address)
		}
	}
	return nil
}

type Service struct {
	Name   string `json:"name"`
	Active bool   `json:"active"`
}

type Status struct {
	Hostname  string    `json:"hostname"`
	Load      float64   `json:"load"`
	CPUs      int       `json:"cpus"`
	MemTotal  uint64    `json:"mem_total"`
	MemUsed   uint64    `json:"mem_used"`
	DiskTotal uint64    `json:"disk_total"`
	DiskUsed  uint64    `json:"disk_used"`
	UptimeSec float64   `json:"uptime_sec"`
	CPUBusy   uint64    `json:"cpu_busy"` // counters since the server started
	CPUAll    uint64    `json:"cpu_all"`
	NetIn     uint64    `json:"net_in"`
	NetOut    uint64    `json:"net_out"`
	Services  []Service `json:"services"`
}

// Record is one DNS record. Name is relative to the zone: "@", "www", "*".
type Record struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	Type     string `json:"type"`
	Value    string `json:"value"`
	Priority int    `json:"priority"`
	TTL      int    `json:"ttl"`
}

var (
	reRecName = regexp.MustCompile(`^(@|\*|(\*\.)?[a-z0-9_]([a-z0-9_-]{0,61}[a-z0-9_])?(\.[a-z0-9_]([a-z0-9_-]{0,61}[a-z0-9_])?)*)$`)
	reTarget  = regexp.MustCompile(`^([a-z0-9_]([a-z0-9_-]{0,61}[a-z0-9_])?\.)*[a-z0-9_]([a-z0-9_-]{0,61}[a-z0-9_])?\.?$`)
	reSRV     = regexp.MustCompile(`^[0-9]{1,5} [0-9]{1,5} ([a-z0-9_-]{1,63}\.)+[a-z0-9-]{2,63}\.?$`)
	reCAA     = regexp.MustCompile(`^[0-9]{1,3} (issue|issuewild|iodef) "[A-Za-z0-9.:;@/=_ -]{0,200}"$`)
)

func (r Record) Validate() error {
	if len(r.Name) > 200 || !reRecName.MatchString(r.Name) {
		return errors.New("the record name is not valid; use @ for the domain itself")
	}
	if r.TTL < 60 || r.TTL > 604800 {
		return errors.New("TTL must be between 60 and 604800 seconds")
	}
	if r.Priority < 0 || r.Priority > 65535 {
		return errors.New("priority must be between 0 and 65535")
	}
	bad := func(what string) error { return fmt.Errorf("the value is not valid: %s", what) }
	switch r.Type {
	case "A":
		if ip, err := netip.ParseAddr(r.Value); err != nil || !ip.Is4() {
			return bad("an A record needs an IPv4 address")
		}
	case "AAAA":
		if ip, err := netip.ParseAddr(r.Value); err != nil || !ip.Is6() || ip.Zone() != "" {
			return bad("an AAAA record needs an IPv6 address")
		}
	case "CNAME", "MX", "NS":
		if len(r.Value) > 253 || !reTarget.MatchString(r.Value) {
			return bad("enter a host name")
		}
		if r.Type != "MX" && r.Name == "@" {
			return errors.New(r.Type + " records cannot be placed on the domain itself")
		}
	case "TXT":
		if r.Value == "" || len(r.Value) > 2000 {
			return bad("text must be 1 to 2000 characters")
		}
		for _, c := range r.Value {
			if c < 32 || c > 126 {
				return bad("use plain characters only")
			}
		}
	case "SRV":
		if !reSRV.MatchString(r.Value) {
			return bad(`use "weight port host"`)
		}
	case "CAA":
		if !reCAA.MatchString(r.Value) {
			return bad(`use 0 issue "letsencrypt.org"`)
		}
	default:
		return errors.New("unknown record type")
	}
	return nil
}

type Zone struct {
	Domain      string   `json:"domain"`
	Nameservers []string `json:"nameservers"`
	Serial      int64    `json:"serial"`
	Records     []Record `json:"records"`
}

func (z Zone) Validate() error {
	if !Domain(z.Domain) {
		return errors.New("invalid domain name")
	}
	if len(z.Nameservers) == 0 || z.Serial <= 0 || z.Serial > 1<<32-1 {
		return errors.New("name servers are not set up")
	}
	for _, n := range z.Nameservers {
		if !Domain(n) {
			return errors.New("invalid name server")
		}
	}
	kinds := map[string]map[string]bool{}
	for _, r := range z.Records {
		if err := r.Validate(); err != nil {
			return fmt.Errorf("%s %s: %w", r.Type, r.Name, err)
		}
		if kinds[r.Name] == nil {
			kinds[r.Name] = map[string]bool{}
		}
		if r.Type == "CNAME" && len(kinds[r.Name]) > 0 || kinds[r.Name]["CNAME"] {
			return fmt.Errorf("%s has a CNAME, so it cannot have any other record", r.Name)
		}
		kinds[r.Name][r.Type] = true
	}
	return nil
}

// File renders the zone in the standard zone file format.
func (z Zone) File() string {
	host := func(v string) string { // names without a dot belong to this zone
		if strings.HasSuffix(v, ".") {
			return v
		}
		if !strings.Contains(v, ".") {
			return v + "." + z.Domain + "."
		}
		return v + "."
	}
	var b strings.Builder
	fmt.Fprintf(&b, "$ORIGIN %s.\n@ 3600 IN SOA %s. hostmaster.%s. %d 10800 3600 604800 3600\n", z.Domain, z.Nameservers[0], z.Domain, z.Serial)
	for _, n := range z.Nameservers {
		fmt.Fprintf(&b, "@ 3600 IN NS %s.\n", n)
	}
	for _, r := range z.Records {
		v := r.Value
		switch r.Type {
		case "CNAME", "NS":
			v = host(v)
		case "MX":
			v = fmt.Sprintf("%d %s", r.Priority, host(v))
		case "SRV":
			f := strings.Fields(v)
			v = fmt.Sprintf("%d %s %s %s", r.Priority, f[0], f[1], host(f[2]))
		case "TXT":
			var parts []string
			for len(v) > 0 {
				n := min(255, len(v))
				parts = append(parts, `"`+strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(v[:n])+`"`)
				v = v[n:]
			}
			v = strings.Join(parts, " ")
		}
		fmt.Fprintf(&b, "%s %d IN %s %s\n", r.Name, r.TTL, r.Type, v)
	}
	return b.String()
}
