// Copyright (C) 2026 Marwan Shokry
// SPDX-License-Identifier: AGPL-3.0-only. Additional terms: see NOTICE

package spec

import (
	"errors"
	"regexp"
	"strings"
)

var (
	reSnapshot = regexp.MustCompile(`^[0-9a-f]{64}$`)
	reEndpoint = regexp.MustCompile(`^https?://[a-z0-9.-]+(:[0-9]{1,5})?$`)
	reBucket   = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$`)
	reFolder   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,60}$`)
	reAccess   = regexp.MustCompile(`^[\x21-\x7e]{1,200}$`)
	reRegion   = regexp.MustCompile(`^[a-z0-9-]{0,40}$`)
)

func Snapshot(s string) bool { return reSnapshot.MatchString(s) }

// Backup is what one hosting account has.
type Backup struct {
	ID        int64      `json:"id"`
	Username  string     `json:"username"`
	Suspended bool       `json:"suspended"`
	Databases []Database `json:"databases"`
	Domains   []string   `json:"domains"` // with email
}

func (b Backup) Validate() error {
	if b.ID <= 0 || !Username(b.Username) {
		return errors.New("invalid account")
	}
	for _, d := range b.Databases {
		if err := d.Validate(); err != nil || d.Username != b.Username {
			return errors.New("invalid database name")
		}
	}
	for _, d := range b.Domains {
		if !Domain(d) {
			return errors.New("invalid domain name")
		}
	}
	return nil
}

// Away is storage in another place that speaks S3.
type Away struct {
	Endpoint  string `json:"endpoint"`
	Region    string `json:"region"`
	Bucket    string `json:"bucket"`
	Folder    string `json:"folder"`
	Key       string `json:"key"`
	Secret    string `json:"secret"`
	PathStyle bool   `json:"path_style"`
}

func (a Away) Validate() error {
	if a.Bucket == "" {
		return nil
	}
	switch {
	case !reEndpoint.MatchString(a.Endpoint):
		return errors.New("the address must look like https://s3.example.com")
	case !reBucket.MatchString(a.Bucket):
		return errors.New("the bucket name is not valid")
	case !reFolder.MatchString(a.Folder):
		return errors.New("the folder can have letters, numbers, - and _")
	case !reRegion.MatchString(a.Region):
		return errors.New("the region is not valid")
	case !reAccess.MatchString(a.Key) || a.Secret != "" && !reAccess.MatchString(a.Secret):
		return errors.New("enter the access key and the secret key")
	}
	return nil
}

type Snapshots struct {
	IDs []string `json:"ids"`
}

func (s Snapshots) Validate() error {
	for _, id := range s.IDs {
		if !Snapshot(id) {
			return errors.New("invalid backup")
		}
	}
	return nil
}

// Restore puts one thing of a backup back: a website, a database or a mailbox.
type Restore struct {
	Account  int64    `json:"account"`
	Username string   `json:"username"`
	Snapshot string   `json:"snapshot"`
	What     string   `json:"what"`
	Site     *Site    `json:"site,omitempty"`
	SourceID int64    `json:"source_id"` // the number the website had then
	Database Database `json:"database"`
	Mailbox  string   `json:"mailbox"`
}

func (r Restore) Validate() error {
	if r.Account <= 0 || !Username(r.Username) || !Snapshot(r.Snapshot) {
		return errors.New("invalid backup")
	}
	switch r.What {
	case "website":
		if r.Site == nil || r.SourceID <= 0 || r.Site.Username != r.Username {
			return errors.New("invalid website")
		}
		return r.Site.Validate()
	case "database":
		if r.Database.Username != r.Username {
			return errors.New("invalid database name")
		}
		return r.Database.Validate()
	case "mailbox":
		local, domain, _ := strings.Cut(r.Mailbox, "@")
		if !Local(local) || !Domain(domain) {
			return errors.New("invalid mailbox")
		}
		return nil
	}
	return errors.New("choose what to restore")
}
