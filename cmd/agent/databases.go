// Copyright (C) 2026 Marwan Shokry
// SPDX-License-Identifier: AGPL-3.0-only. Additional terms: see NOTICE

package main

import (
	"compress/gzip"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"hostpanel/internal/spec"
)

/* Three kinds of database:
   mysql     one MariaDB for every customer, each with its own login
   postgres  one PostgreSQL for every customer, apart from the panel's own
   mongo     one small FerretDB for each customer, in the customer's network */

func sql(ctx context.Context, q string) (string, error) {
	return run(ctx, q, "mariadb", "--batch", "--skip-column-names")
}

func pg(ctx context.Context, db, q string) (string, error) {
	return run(ctx, q, "runuser", "-u", "postgres", "--", "psql", "-X", "-q", "-h", pgSocket, "-p", "5433", "-v", "ON_ERROR_STOP=1", "-tA", "-F", "\t", "-d", db)
}

func grantName(db string) string { return strings.ReplaceAll(db, "_", `\_`) } // "_" is a wildcard in GRANT

func dbCreate(ctx context.Context, d spec.Database) (any, error) {
	if _, _, err := lookup(d.Username); err != nil {
		return nil, err
	}
	if d.Password == "" {
		return nil, errors.New("a password is required")
	}
	var err error
	switch d.Kind {
	case "mysql":
		_, err = sql(ctx, fmt.Sprintf("CREATE DATABASE `%[1]s` CHARACTER SET utf8mb4;\nCREATE USER '%[1]s'@'localhost' IDENTIFIED BY '%[2]s' %[4]s;\nGRANT %[5]s ON `%[3]s`.* TO '%[1]s'@'localhost';\n", d.Name, d.Password, grantName(d.Name), mysqlLimits, mysqlRights(d.Username)))
	case "postgres":
		_, err = pg(ctx, "postgres", fmt.Sprintf("CREATE ROLE %[1]s LOGIN CONNECTION LIMIT 30 PASSWORD '%[2]s';\nALTER ROLE %[1]s %[3]s;\nALTER ROLE %[1]s %[4]s;\nCREATE DATABASE %[1]s OWNER %[1]s TEMPLATE template0 ENCODING 'UTF8';\nREVOKE ALL ON DATABASE %[1]s FROM PUBLIC;\n", d.Name, d.Password, pgTimeout, pgRights(d.Username)))
	case "mongo":
		if err = mongoStart(ctx, d.Username); err == nil {
			err = mongoUser(ctx, d.Username, d.Name, d.Password)
		}
	}
	return nil, err
}

func dbDelete(ctx context.Context, d spec.Database) (any, error) {
	var err error
	switch d.Kind {
	case "mysql":
		_, err = sql(ctx, fmt.Sprintf("DROP DATABASE IF EXISTS `%[1]s`;\nDROP USER IF EXISTS '%[1]s'@'localhost';\n", d.Name))
	case "postgres":
		// the tool's own login may still be a member of the database's login
		_, err = pg(ctx, "postgres", fmt.Sprintf("DROP DATABASE IF EXISTS %[1]s WITH (FORCE);\nDROP ROLE IF EXISTS %[1]s;\n", d.Name))
	case "mongo":
		if _, e := os.Stat(mongoKey(d.Username)); e != nil {
			return nil, nil
		}
		if err = mongoStart(ctx, d.Username); err != nil {
			return nil, err
		}
		if _, err = mongoSQL(ctx, d.Username, fmt.Sprintf("SELECT documentdb_api.drop_database('%s');", d.Name)); err == nil {
			mongoSQL(ctx, d.Username, fmt.Sprintf(`SELECT documentdb_api.drop_user('{"dropUser":"%s"}');`, d.Name))
		}
	}
	return nil, err
}

func dbPassword(ctx context.Context, d spec.Database) (any, error) {
	if d.Password == "" {
		return nil, errors.New("a password is required")
	}
	var err error
	switch d.Kind {
	case "mysql":
		_, err = sql(ctx, fmt.Sprintf("ALTER USER '%s'@'localhost' IDENTIFIED BY '%s';\n", d.Name, d.Password))
	case "postgres":
		_, err = pg(ctx, "postgres", fmt.Sprintf("ALTER ROLE %s PASSWORD '%s';\n", d.Name, d.Password))
	case "mongo":
		if err = mongoStart(ctx, d.Username); err == nil {
			_, err = mongoSQL(ctx, d.Username, fmt.Sprintf(`SELECT documentdb_api.update_user('{"updateUser":"%s","pwd":"%s"}');`, d.Name, d.Password))
		}
	}
	return nil, err
}

type dbTable struct {
	Name  string `json:"name"`
	Rows  int64  `json:"rows"`
	Bytes int64  `json:"bytes"`
}

// dbInfo is what the settings screen of a database shows.
func dbInfo(ctx context.Context, d spec.Database) (any, error) {
	out := struct {
		Version    string    `json:"version"`
		Charset    string    `json:"charset"`
		Bytes      int64     `json:"bytes"`
		Tables     []dbTable `json:"tables"`
		Extensions []string  `json:"extensions"`
		Available  []string  `json:"available"`
	}{Tables: []dbTable{}, Extensions: []string{}, Available: []string{}}
	var head, tables string
	var err error
	switch d.Kind {
	case "mysql":
		head, err = sql(ctx, fmt.Sprintf("SELECT version(), concat(default_character_set_name,' ',default_collation_name) FROM information_schema.schemata WHERE schema_name='%s';", d.Name))
		if err == nil {
			tables, err = sql(ctx, fmt.Sprintf("SELECT table_name, coalesce(table_rows,0), coalesce(data_length+index_length,0) FROM information_schema.tables WHERE table_schema='%s' ORDER BY 3 DESC, 1 LIMIT 500;", d.Name))
		}
	case "postgres":
		head, err = pg(ctx, d.Name, "SELECT current_setting('server_version'), pg_encoding_to_char(encoding)||' '||datcollate FROM pg_database WHERE datname=current_database();")
		if err == nil {
			tables, err = pg(ctx, d.Name, "SELECT n.nspname||'.'||c.relname, greatest(c.reltuples,0)::bigint, pg_total_relation_size(c.oid) FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace WHERE c.relkind IN ('r','m','p') AND n.nspname NOT IN ('pg_catalog','information_schema') ORDER BY 3 DESC, 1 LIMIT 500;")
		}
		if err == nil {
			var x string
			x, err = pg(ctx, d.Name, "SELECT extname FROM pg_extension WHERE extname<>'plpgsql' ORDER BY 1;")
			out.Extensions = append(out.Extensions, strings.Fields(x)...)
			x, _ = pg(ctx, d.Name, "SELECT name FROM pg_available_extensions WHERE installed_version IS NULL ORDER BY 1;")
			for _, e := range strings.Fields(x) {
				if extensions[e] {
					out.Available = append(out.Available, e)
				}
			}
		}
	case "mongo":
		if err = mongoStart(ctx, d.Username); err != nil {
			return nil, err
		}
		head = "FerretDB 2 (speaks MongoDB)\tUTF8 BSON"
		tables, err = mongoSQL(ctx, d.Username, fmt.Sprintf("SELECT collection_name, greatest(c.reltuples,0)::bigint, pg_total_relation_size(c.oid) FROM documentdb_api_catalog.collections k JOIN pg_class c ON c.oid=('documentdb_data.documents_'||k.collection_id)::regclass WHERE database_name='%s' ORDER BY 3 DESC;", d.Name))
	}
	if err != nil {
		return nil, err
	}
	out.Version, out.Charset, _ = strings.Cut(strings.TrimSpace(head), "\t")
	for _, l := range strings.Split(strings.TrimSpace(tables), "\n") {
		f := strings.Split(l, "\t")
		if len(f) != 3 {
			continue
		}
		t := dbTable{Name: f[0]}
		fmt.Sscan(f[1], &t.Rows)
		fmt.Sscan(f[2], &t.Bytes)
		out.Bytes += t.Bytes
		out.Tables = append(out.Tables, t)
	}
	return out, nil
}

// extensions of PostgreSQL that cannot read files or reach the network
var extensions = map[string]bool{"pg_trgm": true, "unaccent": true, "citext": true, "hstore": true, "pgcrypto": true, "uuid-ossp": true, "fuzzystrmatch": true, "btree_gin": true, "btree_gist": true, "intarray": true, "ltree": true, "tablefunc": true, "vector": true}

type extReq struct {
	spec.Database
	Extension string `json:"extension"`
	On        bool   `json:"on"`
}

func (e extReq) Validate() error {
	if e.Kind != "postgres" || !extensions[e.Extension] {
		return errors.New("this extension is not available")
	}
	return e.Database.Validate()
}

func dbExtension(ctx context.Context, e extReq) (any, error) {
	q := `CREATE EXTENSION IF NOT EXISTS "%s";`
	if !e.On {
		q = `DROP EXTENSION IF EXISTS "%s";`
	}
	_, err := pg(ctx, e.Name, fmt.Sprintf(q, e.Extension))
	return nil, err
}

// dbDump streams a compressed copy of a database.
func dbDump(w http.ResponseWriter, r *http.Request) {
	var d spec.Database
	if err := json.NewDecoder(r.Body).Decode(&d); err != nil || d.Validate() != nil {
		reply(w, 400, map[string]string{"error": "invalid database name"})
		return
	}
	var c *exec.Cmd
	switch d.Kind {
	case "mysql":
		c = exec.CommandContext(r.Context(), "mariadb-dump", "--single-transaction", "--quick", "--routines", "--triggers", d.Name)
	case "postgres":
		c = exec.CommandContext(r.Context(), "runuser", "-u", "postgres", "--", "pg_dump", "-h", pgSocket, "-p", "5433", "--no-owner", "--no-privileges", d.Name)
	default:
		reply(w, 400, map[string]string{"error": "export this database from its tool"})
		return
	}
	var errs strings.Builder
	c.Stderr = &errs
	out, err := c.StdoutPipe()
	if err == nil {
		err = c.Start()
	}
	if err != nil {
		reply(w, 500, map[string]string{"error": err.Error()})
		return
	}
	w.Header().Set("Content-Type", "application/gzip")
	z := gzip.NewWriter(w)
	_, err = io.Copy(z, out)
	if e := c.Wait(); err == nil {
		err = e
	}
	if err != nil {
		panic(http.ErrAbortHandler) // the download fails instead of looking complete
	}
	z.Close()
}

/* ---- MongoDB-type databases ---- */

func mongoKey(user string) string { return stateDir + "/mongo/" + user }

func randHex() string { b := make([]byte, 16); rand.Read(b); return hex.EncodeToString(b) }

// mongoStart makes sure the customer's own database server exists and runs.
func mongoStart(ctx context.Context, user string) error {
	uid, gid, err := lookup(user)
	if err != nil {
		return err
	}
	for _, img := range []string{imgDocDB, imgFerret} {
		if err := getImage(ctx, img); err != nil {
			return err
		}
	}
	key, err := os.ReadFile(mongoKey(user))
	if err != nil {
		key = []byte(randHex())
		if err := writeFile(mongoKey(user), string(key), 0o600); err != nil {
			return err
		}
	}
	data := filepath.Join(dataRoot, user, "mongo")
	if err := os.Mkdir(data, 0o700); err == nil {
		os.Chown(data, uid, gid)
	}
	name := "panel-" + user + "-mongo"
	env := fmt.Sprintf("POSTGRES_USER=panel\nPOSTGRES_PASSWORD=%[1]s\nPOSTGRES_DB=postgres\nPGDATA=/data/pg\nFERRETDB_POSTGRESQL_URL=postgres://panel:%[1]s@127.0.0.1:5432/postgres\nFERRETDB_STATE_DIR=/tmp\nFERRETDB_TELEMETRY=disable\nFERRETDB_DEBUG_ADDR=-\nFERRETDB_LOG_LEVEL=warn\n", key)
	if err := writeFile(stateDir+"/mongo/"+user+".env", env, 0o600); err != nil {
		return err
	}
	common := fmt.Sprintf("User=%d\nGroup=%d\nReadOnly=true\nDropCapability=all\nNoNewPrivileges=true\nPull=never\nEnvironmentFile=%s/mongo/%s.env\nTmpfs=/tmp:mode=1777\n%s", uid, gid, stateDir, user, devExtra())
	service := "\n[Service]\nSlice=panel-" + user + ".slice\nRestart=always\nRestartSec=2\nTimeoutStartSec=120\n"
	engine := fmt.Sprintf("[Unit]\nStartLimitIntervalSec=0\nDescription=MongoDB-type databases of %[1]s\nUpholds=%[2]s-api.service\n\n[Container]\nContainerName=%[2]s\nImage=%[3]s\nExec=postgres -c cron.log_run=off -c cron.log_statement=off -c log_min_messages=fatal -c shared_buffers=64MB\nNetwork=panel-%[1]s.network\nNetworkAlias=mongo\nVolume=%[4]s:/data\nTmpfs=/run/postgresql:mode=1777\n%[5]s%[6]s\n[Install]\nWantedBy=multi-user.target\n", user, name, imgDocDB, data, common, service)
	api := fmt.Sprintf("[Unit]\nStartLimitIntervalSec=0\nDescription=MongoDB language for %[1]s\nBindsTo=%[2]s.service\nAfter=%[2]s.service\n\n[Container]\nContainerName=%[2]s-api\nImage=%[3]s\nNetwork=%[2]s.container\n%[4]s%[5]s", user, name, imgFerret, common, service)
	changed := false
	for f, body := range map[string]string{name: engine, name + "-api": api} {
		f = quadlets + "/" + f + ".container"
		if old, _ := os.ReadFile(f); string(old) != body {
			changed = true
			if err := writeFile(f, body, 0o644); err != nil {
				return err
			}
		}
	}
	if changed {
		if _, err := run(ctx, "", "systemctl", "daemon-reload"); err != nil {
			return err
		}
	}
	if _, err := run(ctx, "", "systemctl", "start", name+".service"); err != nil {
		return err
	}
	for i := 0; i < 120; i++ {
		if _, err = mongoSQL(ctx, user, "SELECT count(*) FROM documentdb_api_catalog.collections;"); err == nil {
			return nil
		}
		time.Sleep(500 * time.Millisecond)
	}
	return fmt.Errorf("the MongoDB-type database did not start: %w", err)
}

// mongoStop takes it offline and keeps its data.
func mongoStop(ctx context.Context, user string) {
	for _, u := range []string{"panel-" + user + "-mongo-api", "panel-" + user + "-mongo"} {
		run(ctx, "", "systemctl", "stop", u+".service")
		os.Remove(quadlets + "/" + u + ".container")
	}
}

// mongoSQL talks to the engine under FerretDB. The password travels in the
// container's own environment.
func mongoSQL(ctx context.Context, user, q string) (string, error) {
	return run(ctx, q, "podman", "exec", "-i", "panel-"+user+"-mongo", "sh", "-c", `PGPASSWORD=$POSTGRES_PASSWORD exec psql -X -q -h 127.0.0.1 -U panel -d postgres -v ON_ERROR_STOP=1 -tA -F "$(printf '\t')"`)
}

func mongoUser(ctx context.Context, user, name, pw string) error {
	_, err := mongoSQL(ctx, user, fmt.Sprintf(`SELECT documentdb_api.create_user('{"createUser":"%s","pwd":"%s","roles":[{"role":"readWriteAnyDatabase","db":"admin"},{"role":"clusterAdmin","db":"admin"}]}');`, name, pw))
	return err
}

/* ---- phpMyAdmin, Adminer and DbGate ----
   Each runs in the customer's own container limits with a login that exists
   only while the tool is open. */

func toolUnit(t spec.Tool) string { return "panel-" + t.Username + "-db" + t.Kind }

const adminerLogin = `<?php
namespace { class PanelLogin extends \Adminer\Plugin {
  function credentials() { return [getenv('PANEL_DB_HOST'), getenv('PANEL_DB_USER'), getenv('PANEL_DB_PASSWORD')]; }
  function login($login, $password) { return true; }
  function databases($flush = true) { return array_filter(explode(' ', getenv('PANEL_DB_NAMES'))); }
  function loginForm() {
    echo "<input type='hidden' name='auth[driver]' value='pgsql'><input type='hidden' name='auth[server]' value='" . \Adminer\h(getenv('PANEL_DB_HOST')) . "'><input type='hidden' name='auth[username]' value='" . \Adminer\h(getenv('PANEL_DB_USER')) . "'><input type='hidden' name='auth[db]' value='" . \Adminer\h(explode(' ', getenv('PANEL_DB_NAMES'))[0]) . "'><p>Your databases are ready.</p><p><input type='submit' value='Open'></p>";
    if (!$_GET) echo \Adminer\script("qsl('input').form.submit();"); // opens by itself, but never again and again after an error
    return true;
  }
} return new PanelLogin; }
`

const pmaApache = `ServerName localhost
Listen 8080
PidFile /tmp/httpd.pid
<VirtualHost *:8080>
  DocumentRoot /var/www/html
  Alias /mysql/ /var/www/html/
  SetEnvIf X-Forwarded-Proto "^https$" HTTPS=on
  ErrorLog /proc/self/fd/2
</VirtualHost>
`

func toolStart(ctx context.Context, t spec.Tool) (any, error) {
	uid, gid, err := lookup(t.Username)
	if err != nil {
		return nil, err
	}
	if len(t.Databases) == 0 || t.Base == "" {
		return nil, errors.New("make a database first")
	}
	img := map[string]string{"mysql": imgPMA, "postgres": imgAdminer, "mongo": imgDbGate}[t.Kind]
	if err := getImage(ctx, img); err != nil {
		return nil, err
	}
	login, pw, name := t.Username+"_panel", randHex(), toolUnit(t)
	if err := toolPrepare(ctx, t, img, login, pw, name, uid, gid); err != nil {
		return nil, err
	}
	return nil, waitHTTP(ctx, t.Port)
}

func toolPrepare(ctx context.Context, t spec.Tool, img, login, pw, name string, uid, gid int) (err error) {
	mu.Lock()
	defer mu.Unlock()
	toolLogin(ctx, t)
	dir := stateDir + "/tools/" + name
	os.RemoveAll(dir)
	if err := os.Mkdir(dir, 0o750); err != nil {
		return err
	}
	os.Chown(dir, 0, gid)
	put := func(file, body string) string {
		if e := writeFile(dir+"/"+file, body, 0o640); e != nil && err == nil {
			err = e
		}
		os.Chown(dir+"/"+file, 0, gid)
		return "Volume=" + dir + "/" + file + ":"
	}
	var extra, env string
	port := 8080
	switch t.Kind {
	case "mysql":
		q := fmt.Sprintf("CREATE USER '%s'@'localhost' IDENTIFIED BY '%s' %s;\n", login, pw, mysqlLimits)
		for _, d := range t.Databases {
			q += fmt.Sprintf("GRANT %s ON `%s`.* TO '%s'@'localhost';\n", mysqlRights(t.Username), grantName(d), login)
		}
		if _, err := sql(ctx, q); err != nil {
			return err
		}
		conf := fmt.Sprintf("<?php\n$cfg['blowfish_secret'] = '%s';\n$cfg['PmaAbsoluteUri'] = '%s';\n$cfg['TempDir'] = '/tmp';\n$cfg['VersionCheck'] = false;\n$cfg['SendErrorReports'] = 'never';\n$cfg['ShowCreateDb'] = false;\n$cfg['Servers'][1] = ['auth_type' => 'config', 'host' => 'localhost', 'socket' => '/run/mysqld/mysqld.sock', 'user' => '%s', 'password' => '%s', 'compress' => false, 'AllowNoPassword' => false, 'hide_db' => '^(information_schema|performance_schema|mysql|sys)$'];\n", randHex(), t.Base, login, pw)
		extra = put("config.php", conf) + "/etc/phpmyadmin/config.inc.php:ro\n" + put("apache.conf", pmaApache) + "/etc/apache2/sites-enabled/000-default.conf:ro\n" +
			"Volume=" + stateDir + "/empty.conf:/etc/apache2/ports.conf:ro\nVolume=/run/mysqld:/run/mysqld:ro\nTmpfs=/sessions:mode=1777\nEnvironment=APACHE_RUN_DIR=/tmp APACHE_LOCK_DIR=/tmp APACHE_PID_FILE=/tmp/httpd.pid\nEntrypoint=apache2-foreground\n"
	case "postgres":
		q := fmt.Sprintf("CREATE ROLE %[1]s LOGIN CONNECTION LIMIT 30 PASSWORD '%[2]s';\nALTER ROLE %[1]s %[3]s;\n", login, pw, pgTimeout)
		for _, d := range t.Databases {
			q += fmt.Sprintf("GRANT %[1]s TO %[2]s;\nALTER ROLE %[2]s IN DATABASE %[1]s SET role = '%[1]s';\n", d, login)
		}
		if _, err := pg(ctx, "postgres", q); err != nil {
			return err
		}
		env = fmt.Sprintf("PANEL_DB_HOST=:%s\nPANEL_DB_USER=%s\nPANEL_DB_PASSWORD=%s\nPANEL_DB_NAMES=%s\n", "/run/postgresql", login, pw, strings.Join(t.Databases, " "))
		extra = put("login.php", adminerLogin) + "/var/www/html/plugins-enabled/panel.php:ro\nVolume=" + pgSocket + ":/run/postgresql:ro\nEnvironment=PGPORT=5433\nEntrypoint=php\nExec=-S 0.0.0.0:8080 -t /var/www/html\n"
	case "mongo":
		if err := mongoStart(ctx, t.Username); err != nil {
			return err
		}
		if err := mongoUser(ctx, t.Username, login, pw); err != nil {
			return err
		}
		port = 3000
		env = fmt.Sprintf("HOME=/tmp\nWEB_ROOT=/mongo\nCONNECTIONS=con1\nLABEL_con1=%s\nURL_con1=mongodb://%s:%s@mongo:27017/\nENGINE_con1=mongo@dbgate-plugin-mongo\n", t.Username, login, pw)
		extra = "Entrypoint=node\nExec=/home/dbgate-docker/bundle.js --listen-api\nWorkingDir=/home/dbgate-docker\n"
	}
	put("env", env)
	extra += "EnvironmentFile=" + dir + "/env\n"
	if err != nil {
		return err
	}
	unit := fmt.Sprintf("[Unit]\nStartLimitIntervalSec=0\nDescription=Database tool of %[1]s\n\n[Container]\nContainerName=%[2]s\nImage=%[3]s\nUser=%[4]d\nGroup=%[5]d\nNetwork=panel-%[1]s.network\nPublishPort=127.0.0.1:%[6]d:%[7]d\nReadOnly=true\nDropCapability=all\nNoNewPrivileges=true\nPull=never\nTmpfs=/tmp:mode=1777\n%[8]s%[9]s\n[Service]\nSlice=panel-%[1]s.slice\nRestart=no\nTimeoutStartSec=120\n", t.Username, name, img, uid, gid, t.Port, port, extra, devExtra())
	if err := writeFile(quadlets+"/"+name+".container", unit, 0o644); err != nil {
		return err
	}
	if _, err := run(ctx, "", "systemctl", "daemon-reload"); err != nil {
		return err
	}
	if _, err := run(ctx, "", "systemctl", "restart", name+".service"); err != nil {
		return err
	}
	return nil
}

// toolLogin removes the login a tool used.
func toolLogin(ctx context.Context, t spec.Tool) {
	login := t.Username + "_panel"
	switch t.Kind {
	case "mysql":
		sql(ctx, "DROP USER IF EXISTS '"+login+"'@'localhost';")
	case "postgres":
		pg(ctx, "postgres", "SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE usename='"+login+"';\nDROP ROLE IF EXISTS "+login+";")
	case "mongo":
		if _, err := os.Stat(mongoKey(t.Username)); err == nil {
			mongoSQL(ctx, t.Username, `SELECT documentdb_api.drop_user('{"dropUser":"`+login+`"}');`)
		}
	}
}

func toolStop(ctx context.Context, t spec.Tool) (any, error) {
	if _, _, err := lookup(t.Username); err != nil {
		return nil, err
	}
	mu.Lock()
	defer mu.Unlock()
	name := toolUnit(t)
	if _, err := os.Stat(quadlets + "/" + name + ".container"); err != nil {
		return nil, nil
	}
	run(ctx, "", "systemctl", "stop", name+".service")
	os.Remove(quadlets + "/" + name + ".container")
	os.RemoveAll(stateDir + "/tools/" + name)
	toolLogin(ctx, t)
	_, err := run(ctx, "", "systemctl", "daemon-reload")
	return nil, err
}

// getImage downloads something only some customers need, the first time.
func getImage(ctx context.Context, img string) error {
	if _, err := run(ctx, "", "podman", "image", "exists", img); err == nil {
		return nil
	}
	_, err := run(ctx, "", "podman", "pull", "-q", "--retry=3", img)
	return err
}
