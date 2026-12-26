// Copyright (C) 2026 Marwan Shokry
// SPDX-License-Identifier: AGPL-3.0-only. Additional terms: see NOTICE

package spec

import (
	"errors"
	"regexp"
	"strings"
)

var (
	reGitHTTPS  = regexp.MustCompile(`^https://[A-Za-z0-9.-]+(:[0-9]{1,5})?(/[A-Za-z0-9_~+][A-Za-z0-9._~+-]*)+/?$`)
	reGitSSH    = regexp.MustCompile(`^ssh://[A-Za-z0-9_][A-Za-z0-9._-]*@[A-Za-z0-9][A-Za-z0-9.-]*(:[0-9]{1,5})?(/[A-Za-z0-9_~+][A-Za-z0-9._~+-]*)+$`)
	reGitShort  = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]*@[A-Za-z0-9][A-Za-z0-9.-]*:/?[A-Za-z0-9_~+][A-Za-z0-9._~+-]*(/[A-Za-z0-9_~+][A-Za-z0-9._~+-]*)*$`)
	reGitBranch = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._/+-]{0,99}$`)
	reGitFolder = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]*(/[A-Za-z0-9_][A-Za-z0-9._-]*)*$`)
	reCommit    = regexp.MustCompile(`^[0-9a-f]{40}([0-9a-f]{24})?$`)
)

// Git is where a website's files come from.
type Git struct {
	Site    Site   `json:"site"`
	URL     string `json:"url"`
	Branch  string `json:"branch"`
	Folder  string `json:"folder"`  // of the website, where the files go; empty is the website's own folder
	Commit  string `json:"commit"`  // empty is the newest
	Command string `json:"command"` // runs after the files came, with the website's own software
	NodeCmd string `json:"node_command"`
	Node    string `json:"node"` // the Node.js release for it
}

func (g Git) Validate() error {
	if err := g.Site.Validate(); err != nil {
		return err
	}
	switch {
	case len(g.URL) > 300 || !reGitHTTPS.MatchString(g.URL) && !reGitSSH.MatchString(g.URL) && !reGitShort.MatchString(g.URL):
		return errors.New("the address must look like https://github.com/name/project.git or git@github.com:name/project.git")
	case !reGitBranch.MatchString(g.Branch) || strings.Contains(g.Branch, "..") || strings.Contains(g.Branch, "//") || strings.HasSuffix(g.Branch, "/") || strings.HasSuffix(g.Branch, ".lock"):
		return errors.New("the branch name is not valid")
	case g.Folder != "" && (len(g.Folder) > 200 || !reGitFolder.MatchString(g.Folder)):
		return errors.New("the folder can have letters, numbers, dots, - and _, such as public/wp-content")
	case g.Commit != "" && !reCommit.MatchString(g.Commit):
		return errors.New("invalid commit")
	case len(g.Command) > 2000 || len(g.NodeCmd) > 2000:
		return errors.New("the command is too long")
	case g.Node != "" && !Build(g.Node):
		return errors.New("invalid software version")
	}
	return nil
}
