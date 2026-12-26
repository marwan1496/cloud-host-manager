// Copyright (C) 2026 Marwan Shokry
// SPDX-License-Identifier: AGPL-3.0-only. Additional terms: see NOTICE

package spec

import (
	"errors"
	"strings"
)

// Pair is a database and the one its data goes to.
type Pair struct {
	From Database `json:"from"`
	To   Database `json:"to"`
}

// Copy makes a staging copy of a website, or puts such a copy in the place of
// the live website.
type Copy struct {
	From      Site     `json:"from"`
	To        Site     `json:"to"`
	Live      bool     `json:"live"` // To is the live website: it keeps its settings and its uploads
	HTTPS     bool     `json:"https"`
	Databases []Pair   `json:"databases"`
	Others    []string `json:"others"` // databases that the settings in the copy must not name
	Room      int64    `json:"room"`   // bytes left in the package; 0 is no limit
}

func (c Copy) Validate() error {
	if err := c.From.Validate(); err != nil {
		return err
	}
	if err := c.To.Validate(); err != nil {
		return err
	}
	if c.From.ID == c.To.ID || c.From.Username != c.To.Username || c.From.Kind != c.To.Kind || c.From.Kind == "n8n" {
		return errors.New("these websites cannot be copied")
	}
	for _, p := range c.Databases {
		for _, d := range []Database{p.From, p.To} {
			if err := d.Validate(); err != nil {
				return err
			}
			if d.Username != c.From.Username || d.Kind != p.From.Kind || d.Kind == "mongo" {
				return errors.New("this database cannot be copied")
			}
		}
		if p.From.Name == p.To.Name || !c.Live && !Secret(p.To.Password) {
			return errors.New("invalid database")
		}
	}
	for _, n := range c.Others {
		if !DBName(n) || !strings.HasPrefix(n, c.From.Username+"_") {
			return errors.New("invalid database name")
		}
	}
	return nil
}
