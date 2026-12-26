// Copyright (C) 2026 Marwan Shokry
// SPDX-License-Identifier: AGPL-3.0-only. Additional terms: see NOTICE

package spec

import (
	"errors"
	"regexp"
	"strings"
)

var (
	reImport = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,200}\.tar(\.gz)?$`)
	reTheirs = regexp.MustCompile(`^[A-Za-z0-9_$-]{1,64}$`)
	reRoot   = regexp.MustCompile(`^[^\x00-\x1f\\]{1,400}$`)
)

// ImportSite is one website in a backup of cPanel.
type ImportSite struct {
	Domain string `json:"domain"`
	Root   string `json:"root"` // its folder in the home folder, such as public_html
	Kind   string `json:"kind"` // wordpress or php
	PHP    string `json:"php"`  // such as 8.1; empty when it is not known
	Bytes  int64  `json:"bytes"`
}

type ImportDB struct {
	Name  string   `json:"name"`
	Users []string `json:"users"`
	Bytes int64    `json:"bytes"`
}

type ImportBox struct {
	Address  string `json:"address"`
	Bytes    int64  `json:"bytes"`
	Messages int    `json:"messages"`
	QuotaMB  int    `json:"quota_mb"`
	Hash     string `json:"hash,omitempty"` // empty when the old password cannot be kept
}

// Imported is what a backup of cPanel holds.
type Imported struct {
	Username string       `json:"username"`
	Sites    []ImportSite `json:"sites"`
	DBs      []ImportDB   `json:"dbs"`
	Boxes    []ImportBox  `json:"boxes"`
	Bytes    int64        `json:"bytes"`
	Notes    []Note       `json:"notes"` // what is there but is not brought
}

type Note struct {
	Title string   `json:"title"`
	Lines []string `json:"lines"`
}

func safeRoot(p string) bool {
	return reRoot.MatchString(p) && !strings.HasPrefix(p, "/") && !strings.Contains("/"+p+"/", "/../") && !strings.Contains("/"+p+"/", "/./") && !strings.Contains(p, "//")
}

// Import is one step of bringing an account over.
type Import struct {
	File string `json:"file"`
	ID   int64  `json:"id"`

	Sites []ImportSite `json:"sites"` // to unpack
	DBs   []ImportDB   `json:"dbs"`
	Boxes []ImportBox  `json:"boxes"`

	N        int      `json:"n"` // which of them this step is about
	Site     *Site    `json:"site,omitempty"`
	Names    []Theirs `json:"names"` // what the databases are called now
	Database Database `json:"database"`
	Mailbox  string   `json:"mailbox"`
}

// Theirs is a database under its old name and its new one.
type Theirs struct {
	Name string   `json:"name"`
	To   Database `json:"to"`
}

func ImportFile(s string) bool { return reImport.MatchString(s) && !strings.Contains(s, "..") }

func (i Import) Validate() error {
	if !ImportFile(i.File) || i.ID < 0 || i.N < 0 {
		return errors.New("invalid file name; it must end in .tar.gz")
	}
	for _, s := range i.Sites {
		if !Domain(s.Domain) || !safeRoot(s.Root) {
			return errors.New("invalid website folder")
		}
	}
	for _, d := range i.DBs {
		if !reTheirs.MatchString(d.Name) {
			return errors.New("invalid database name")
		}
	}
	for _, b := range i.Boxes {
		if !Address(b.Address) {
			return errors.New("invalid mailbox")
		}
	}
	for _, n := range i.Names {
		if !reTheirs.MatchString(n.Name) {
			return errors.New("invalid database name")
		}
		if err := n.To.Validate(); err != nil {
			return err
		}
	}
	if i.Site != nil {
		if err := i.Site.Validate(); err != nil {
			return err
		}
	}
	if i.Mailbox != "" && !Address(i.Mailbox) {
		return errors.New("invalid mailbox")
	}
	return nil
}

func Theirname(s string) bool { return reTheirs.MatchString(s) }
func Root(s string) bool      { return safeRoot(s) }

func Address(s string) bool {
	l, d, _ := strings.Cut(s, "@")
	return Local(l) && Domain(d)
}
