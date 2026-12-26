// Copyright (C) 2026 Marwan Shokry
// SPDX-License-Identifier: AGPL-3.0-only. Additional terms: see NOTICE

package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"hostpanel/internal/spec"
)

/* Deploying from Git. Git and the commands after it run as the customer, in
   containers inside the customer's own network and limits, like everything
   else of the customer. The image of VS Code has Git and SSH. */

func gitKey(s spec.Site) string { return fmt.Sprintf("%s/git/%d.key", stateDir, s.ID) }

// siteKey makes the key pair of one website once, and returns the public half.
func siteKey(_ context.Context, s spec.Site) (any, error) {
	uid, gid, err := lookup(s.Username)
	if err != nil {
		return nil, err
	}
	b, err := os.ReadFile(gitKey(s))
	if errors.Is(err, os.ErrNotExist) {
		_, key, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return nil, err
		}
		block, err := ssh.MarshalPrivateKey(key, "")
		if err != nil {
			return nil, err
		}
		b = pem.EncodeToMemory(block)
		if err := os.MkdirAll(stateDir+"/git", 0o711); err != nil {
			return nil, err
		}
		if err := writeFile(gitKey(s), string(b), 0o400); err != nil {
			return nil, err
		}
		if err := os.Chown(gitKey(s), uid, gid); err != nil {
			return nil, err
		}
	} else if err != nil {
		return nil, err
	}
	sig, err := ssh.ParsePrivateKey(b)
	if err != nil {
		return nil, err
	}
	return map[string]string{"key": strings.TrimSpace(string(ssh.MarshalAuthorizedKey(sig.PublicKey()))) + " " + s.Domain}, nil
}

const gitStart = `set -e
export GIT_TERMINAL_PROMPT=0 GIT_ASKPASS=/bin/false GIT_ALLOW_PROTOCOL=https:ssh
export GIT_SSH_COMMAND="ssh -F /dev/null -i /git.key -o IdentitiesOnly=yes -o BatchMode=yes -o ConnectTimeout=20 -o StrictHostKeyChecking=accept-new -o UserKnownHostsFile=/site/.home/.ssh/known_hosts"
mkdir -p /site/.home/.ssh
`

const gitLook = gitStart + `r=$(timeout 60 git ls-remote "$URL" "refs/heads/$BRANCH")
[ -n "$r" ] || { echo "the repository has no branch $BRANCH" >&2; exit 9; }
echo "commit:${r%%[!0-9a-f]*}"
`

// The history lives in .home, which no web server shows. Files that Git does
// not know, such as uploads and .env, stay as they are.
const gitTake = gitStart + `dir=/site/.home/deploy.git to=/site/$FOLDER
[ "$(git --git-dir=$dir config panel.folder 2>/dev/null || echo -)" = "/$FOLDER" ] || rm -rf $dir
[ -d $dir ] || { git init -q --bare $dir; git --git-dir=$dir config panel.folder "/$FOLDER"; }
mkdir -p "$to"
g="git --git-dir=$dir"
if [ -n "$COMMIT" ]; then
  $g cat-file -e "$COMMIT^{commit}" 2>/dev/null || $g fetch -q --depth 1 "$URL" "$COMMIT"
else
  $g fetch -q --depth 1 "$URL" "refs/heads/$BRANCH"
  COMMIT=$($g rev-parse FETCH_HEAD)
fi
$g update-ref "refs/deployed/$COMMIT" "$COMMIT"
echo "before:$($g rev-parse -q --verify HEAD || true)"
cd "$to"
$g --work-tree=. checkout -q -f --detach "$COMMIT"
$g log -1 --format='commit:%H%nauthor:%an%nmessage:%s' "$COMMIT"
`

// deployRun runs one step in a new container with the website's files.
func deployRun(ctx context.Context, s spec.Site, uid, gid int, image string, secs int, dir, script string, env map[string]string, t *tailWriter) (int, error) {
	if err := needImage(ctx, image); err != nil {
		return 255, err
	}
	name := fmt.Sprintf("%s-deploy-%d", s.Unit(), time.Now().UnixNano())
	a := []string{"run", "--rm", "--name", name, "--network=panel-" + s.Username, "--cgroup-parent=panel-" + s.Username + ".slice", "--read-only", "--tmpfs=/tmp:mode=1777", "--cap-drop=all", "--security-opt=no-new-privileges",
		"--log-driver=none", "--user", fmt.Sprintf("%d:%d", uid, gid), "-e", "HOME=/site/.home", "-e", "PGHOST=/run/postgresql", "-e", "PGPORT=5433", "-e", "CI=1", "--entrypoint=timeout", "--workdir=" + dir,
		"-v", siteDir(s) + ":/site", "-v", "/run/mysqld:/run/mysqld:ro", "-v", pgSocket + ":/run/postgresql:ro"}
	if os.Getenv("PANEL_TEST_NO_LIMITS") == "1" {
		a = append(a, "--pids-limit=0")
	} else {
		a = append(a, "--pids-limit=512")
	}
	if spec.Lang(s.Kind, onApache()) == "php" {
		a = append(a, "-v", stateDir+"/php.ini:/usr/local/etc/php/conf.d/panel.ini:ro")
	}
	if s.Redis {
		a = append(a, "-e", "REDIS_HOST="+s.Unit()+"-cache", "-e", "REDIS_PORT=6379", "-e", "REDIS_URL=redis://"+s.Unit()+"-cache:6379")
	}
	if env["URL"] != "" {
		a = append(a, "-v", gitKey(s)+":/git.key:ro")
	}
	for k, v := range env {
		a = append(a, "-e", k+"="+v)
	}
	c := exec.CommandContext(ctx, "podman", append(a, image, "-k", "10", fmt.Sprint(secs), "sh", "-c", script)...)
	c.Cancel = func() error {
		run(context.Background(), "", "podman", "rm", "-f", "-t", "1", name)
		return c.Process.Kill()
	}
	c.Stdout, c.Stderr = t, t
	err := c.Run()
	var x *exec.ExitError
	if errors.As(err, &x) && x.ExitCode() > 0 {
		return x.ExitCode(), nil
	}
	return 0, err
}

func clean(t *tailWriter) string {
	return strings.TrimSpace(strings.ReplaceAll(strings.ToValidUTF8(string(t.b), "?"), "\x00", ""))
}

// field takes one "name:" line out of what a script printed.
func field(out *string, name string) string {
	ls, v := strings.Split(*out, "\n"), ""
	keep := ls[:0]
	for _, l := range ls {
		if x, ok := strings.CutPrefix(l, name+":"); ok && v == "" {
			v = x
		} else {
			keep = append(keep, l)
		}
	}
	*out = strings.TrimSpace(strings.Join(keep, "\n"))
	return v
}

// gitCheck asks for the newest commit of the branch.
func gitCheck(ctx context.Context, g spec.Git) (any, error) {
	uid, gid, err := lookup(g.Site.Username)
	if err != nil {
		return nil, err
	}
	if _, err := siteKey(ctx, g.Site); err != nil {
		return nil, err
	}
	t := &tailWriter{max: 4 << 10}
	code, err := deployRun(ctx, g.Site, uid, gid, imgEditor, 90, "/site", gitLook, map[string]string{"URL": g.URL, "BRANCH": g.Branch}, t)
	if err != nil {
		return nil, err
	}
	out := clean(t)
	c := field(&out, "commit")
	return map[string]string{"commit": c, "error": map[bool]string{true: "", false: out}[code == 0]}, nil
}

type deployed struct {
	Commit  string `json:"commit"`
	Author  string `json:"author"`
	Message string `json:"message"`
	OK      bool   `json:"ok"`
	Output  string `json:"output"`
}

// gitDeploy brings the files and runs the commands. If a command fails, the
// files from before come back.
func gitDeploy(ctx context.Context, g spec.Git) (any, error) {
	uid, gid, err := lookup(g.Site.Username)
	if err != nil {
		return nil, err
	}
	if _, err := siteKey(ctx, g.Site); err != nil {
		return nil, err
	}
	env := map[string]string{"URL": g.URL, "BRANCH": g.Branch, "FOLDER": g.Folder, "COMMIT": g.Commit}
	t := &tailWriter{max: 32 << 10}
	code, err := deployRun(ctx, g.Site, uid, gid, imgEditor, 600, "/site", gitTake, env, t)
	if err != nil {
		return nil, err
	}
	out := clean(t)
	before := field(&out, "before")
	d := deployed{Commit: field(&out, "commit"), Author: field(&out, "author"), Message: field(&out, "message"), OK: code == 0, Output: out}
	if !d.OK {
		return d, nil
	}
	steps := []struct{ image, cmd string }{{siteImage(g.Site), g.Command}, {image("node", g.Node), g.NodeCmd}}
	for _, s := range steps {
		if strings.TrimSpace(s.cmd) == "" {
			continue
		}
		t := &tailWriter{max: 32 << 10}
		code, err := deployRun(ctx, g.Site, uid, gid, s.image, 900, "/site/"+g.Folder, s.cmd, nil, t)
		d.Output = strings.TrimSpace(d.Output + "\n$ " + s.cmd + "\n" + clean(t))
		if err == nil && code == 0 {
			continue
		}
		d.OK = false
		switch {
		case err != nil:
			d.Output += "\n" + err.Error()
		case code == 124 || code == 137:
			d.Output += "\nstopped: it took more than 15 minutes or too much memory"
		default:
			d.Output += fmt.Sprintf("\nthe command failed with code %d", code)
		}
		if before != "" && before != d.Commit {
			env["COMMIT"] = before
			if code, err := deployRun(ctx, g.Site, uid, gid, imgEditor, 600, "/site", gitTake, env, &tailWriter{max: 1 << 10}); err == nil && code == 0 {
				d.Output += "\nthe files of the version before are back"
			}
		}
		break
	}
	return d, nil
}
