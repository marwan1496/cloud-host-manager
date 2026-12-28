-- Copyright (C) 2026 Marwan Shokry
-- SPDX-License-Identifier: AGPL-3.0-only. Additional terms: see NOTICE

create table if not exists plans (
  id bigserial primary key, owner_id bigint, name text not null,
  mem_mb int not null, cpu_pct int not null, max_sites int not null, max_mailboxes int not null, max_databases int not null,
  created_at timestamptz not null default now());
create table if not exists users (
  id bigserial primary key, username text not null unique, email text not null, name text not null default '',
  pw_hash text not null, role text not null check (role in ('admin','reseller','client','customer')),
  parent_id bigint references users(id), plan_id bigint references plans(id),
  status text not null default 'active' check (status in ('active','suspended')),
  renews_on date, price_cents int not null default 0, currency text not null default 'USD', period_months int not null default 12,
  totp_secret text not null default '', totp_on boolean not null default false, totp_last bigint not null default 0,
  created_at timestamptz not null default now());
create table if not exists sessions (
  token_hash bytea primary key, user_id bigint not null references users(id) on delete cascade, expires_at timestamptz not null);
create table if not exists sites (
  id bigserial primary key, user_id bigint not null references users(id), domain text not null unique,
  kind text not null, port int not null unique, https boolean not null default false, created_at timestamptz not null default now());
create table if not exists databases (
  id bigserial primary key, user_id bigint not null references users(id), name text not null unique, created_at timestamptz not null default now());
create table if not exists mail_domains (
  id bigserial primary key, user_id bigint not null references users(id), domain text not null unique,
  token text not null, verified boolean not null default false, dkim text not null default '', created_at timestamptz not null default now());
create table if not exists mailboxes (
  id bigserial primary key, domain_id bigint not null references mail_domains(id) on delete cascade, local text not null,
  hash text not null, quota_mb int not null, created_at timestamptz not null default now(), unique (domain_id, local));
create table if not exists zones (
  id bigserial primary key, user_id bigint not null references users(id), domain text not null unique, serial bigint not null default 1);
create table if not exists records (
  id bigserial primary key, zone_id bigint not null references zones(id) on delete cascade,
  name text not null, type text not null, value text not null, priority int not null default 0, ttl int not null default 3600);
create table if not exists notifications (
  id bigserial primary key, user_id bigint not null references users(id) on delete cascade, about_id bigint not null references users(id) on delete cascade,
  due date not null, stage int not null, body text not null, created_at timestamptz not null default now(), read_at timestamptz,
  unique (user_id, about_id, due, stage));
create table if not exists addons (
  id bigserial primary key, name text not null, url text not null, for_customers boolean not null default false);
create table if not exists audit (
  id bigserial primary key, actor text not null, target_id bigint, action text not null, detail text not null default '',
  error text not null default '', ip text not null, at timestamptz not null default now());

-- an account is off when it, its client or its reseller is deactivated
create or replace function is_off(uid bigint) returns boolean language sql stable as $$
  with recursive up as (
    select id, parent_id, status from users where id = uid
    union all select u.id, u.parent_id, u.status from users u join up on u.id = up.parent_id)
  select coalesce(bool_or(status = 'suspended'), true) from up $$;

create or replace function below(uid bigint) returns setof bigint language sql stable as $$
  with recursive d as (
    select id from users where parent_id = uid
    union all select u.id from users u join d on u.parent_id = d.id)
  select id from d $$;


/* ---- version 3 ---- */

create table if not exists settings (key text primary key, value text not null);

-- PHP, Node.js and Python versions this server offers
create table if not exists runtimes (
  id bigserial primary key, lang text not null, version text not null, enabled boolean not null default true, main boolean not null default false,
  build text not null default '', previous text not null default '', error text not null default '', checked_at timestamptz, updated_at timestamptz,
  unique (lang, version));
insert into runtimes(lang, version, main) select * from (values ('php','8.4',true),('node','24',true),('python','3.14',true)) v where not exists (select 1 from runtimes);
-- versions that exist but are not on this server yet
create table if not exists offers (lang text not null, version text not null, primary key (lang, version));
create table if not exists updates (
  id bigserial primary key, at timestamptz not null default now(), what text not null, detail text not null default '', ok boolean not null default true);

alter table sites add column if not exists version text not null default '';
alter table sites add column if not exists build text not null default '';
alter table sites add column if not exists prev_version text not null default '';
alter table sites add column if not exists prev_build text not null default '';
alter table sites add column if not exists failed_build text not null default '';
alter table sites add column if not exists auto_update boolean not null default true;
alter table sites add column if not exists paused_by text not null default ''; -- '', client or admin
alter table sites add column if not exists custom_conf boolean not null default false;
alter table sites add column if not exists cache int not null default 0;
alter table sites add column if not exists cache_gen int not null default 0;
alter table sites add column if not exists down_since timestamptz;
alter table sites add column if not exists fails int not null default 0;
alter table sites add column if not exists ssh_hash text not null default '';

-- a staging copy knows its live website, and which databases were made for it
alter table sites add column if not exists staging_of bigint references sites(id) on delete set null;

-- roles of people who work for the host
create table if not exists roles (id bigserial primary key, name text not null unique, perms jsonb not null);
insert into roles(name, perms) select * from (values
  ('Support', '{"accounts":"view","websites":"change","email":"change","databases":"change","dns":"change","monitoring":"view","activity":"view"}'::jsonb),
  ('Billing', '{"accounts":"change","plans":"view","renewals":"change"}'::jsonb),
  ('Email manager', '{"accounts":"view","email":"change","monitoring":"view"}'::jsonb)) v
  where not exists (select 1 from roles) and not exists (select 1 from settings where key = 'roles_made');
insert into settings values ('roles_made', '1') on conflict do nothing;
alter table users add column if not exists role_id bigint references roles(id);
alter table users add column if not exists perms jsonb not null default '{}'; -- menus of a client's team member
alter table users drop constraint if exists users_role_check;
alter table users add constraint users_role_check check (role in ('admin','staff','reseller','client','customer','member'));

alter table plans add column if not exists disk_mb int not null default 0; -- 0 is no limit
alter table plans add column if not exists mail_mb int not null default 0;
alter table plans add column if not exists terminal boolean not null default true;
alter table plans add column if not exists web_conf boolean not null default true;
alter table plans add column if not exists mail_hour int not null default 100;
alter table plans add column if not exists mail_day int not null default 500;

-- disk speed: estimated from the server's own speed, own numbers, or no limit
alter table plans add column if not exists disk_mode text not null default 'auto' check (disk_mode in ('auto','own','none'));
alter table plans add column if not exists disk_mbs int not null default 0;
alter table plans add column if not exists disk_ops int not null default 0;

alter table users add column if not exists disk_used bigint not null default 0; -- files and databases
alter table users add column if not exists db_used bigint not null default 0; -- the MySQL and PostgreSQL part of it
alter table users add column if not exists mail_used bigint not null default 0;
alter table users add column if not exists disk_full boolean not null default false;
alter table users add column if not exists mail_hour int; -- the owner's own limits for this account
alter table users add column if not exists mail_day int;
alter table users add column if not exists mail_block text not null default ''; -- why sending is off
alter table users add column if not exists mail_block_at timestamptz;

alter table databases add column if not exists kind text not null default 'mysql';
alter table databases add column if not exists site_id bigint references sites(id) on delete set null;
alter table databases add column if not exists copied boolean not null default false;
alter table databases add column if not exists copy_of bigint references databases(id) on delete set null;

create table if not exists ssh_keys (
  id bigserial primary key, site_id bigint not null references sites(id) on delete cascade, name text not null, key text not null,
  created_at timestamptz not null default now(), unique (site_id, key));

-- notices of every kind; key stops the same one from being sent twice
alter table notifications alter column about_id drop not null;
alter table notifications alter column due drop not null;
alter table notifications alter column stage set default 0;
alter table notifications add column if not exists key text;
alter table notifications add column if not exists link text not null default '';
alter table notifications add column if not exists level text not null default 'info';
create unique index if not exists notifications_key on notifications(user_id, key);

-- renewal date of one domain
create table if not exists domain_dates (
  domain text primary key, user_id bigint not null references users(id) on delete cascade, renews_on date not null, note text not null default '');

create table if not exists site_hours (
  site_id bigint not null references sites(id) on delete cascade, hour timestamptz not null,
  checks int not null default 0, fails int not null default 0, check_ms bigint not null default 0,
  hits int not null default 0, visitors int not null default 0, bytes bigint not null default 0, ms bigint not null default 0, slow int not null default 0,
  cached int not null default 0, s4 int not null default 0, s5 int not null default 0, primary key (site_id, hour));
create table if not exists site_tops (
  site_id bigint not null references sites(id) on delete cascade, day date not null, kind text not null, name text not null,
  hits int not null default 0, ms bigint not null default 0, primary key (site_id, day, kind, name));
create table if not exists site_visitors (
  site_id bigint not null references sites(id) on delete cascade, day date not null, h bytea not null, primary key (site_id, day, h));
create table if not exists server_minutes (
  at timestamptz primary key, cpu real not null, load real not null, mem real not null, disk real not null, net_in bigint not null, net_out bigint not null);
create table if not exists alerts (
  id bigserial primary key, key text not null, body text not null, level text not null, link text not null default '', at timestamptz not null default now(), ended_at timestamptz);
create unique index if not exists alerts_open on alerts(key) where ended_at is null;

create table if not exists jobs (
  id bigserial primary key, site_id bigint not null references sites(id) on delete cascade, name text not null, schedule text not null, command text not null,
  enabled boolean not null default true, last_at timestamptz, last_exit int, last_ms bigint, last_output text not null default '', running boolean not null default false);

alter table mailboxes add column if not exists blocked boolean not null default false;
create table if not exists mail_sent (
  user_id bigint not null references users(id) on delete cascade, box text not null, hour timestamptz not null,
  sent int not null default 0, refused int not null default 0, primary key (box, hour));
create index if not exists mail_sent_user on mail_sent(user_id, hour);
create table if not exists appeals (
  id bigserial primary key, user_id bigint not null references users(id) on delete cascade, reason text not null, what text not null, fix text not null,
  status text not null default 'open' check (status in ('open','approved','declined')), answer text not null default '',
  at timestamptz not null default now(), answered_at timestamptz, answered_by text not null default '');
create unique index if not exists appeals_open on appeals(user_id) where status = 'open';

-- the software a website type runs on; empty when it has no version. On an
-- Apache server static websites run on the PHP image too.
create or replace function lang_of(kind text) returns text language sql stable as $$
  select case when kind in ('node','python') then kind when kind = 'n8n' then ''
    when kind = 'static' and (select value from settings where key = 'web_server') is distinct from 'apache' then '' else 'php' end $$;

-- backups; user_id 0 is the panel itself. No link to users: a deleted
-- account's backups stay until they are too old
create table if not exists backups (
  id bigserial primary key, user_id bigint not null, username text not null, kind text not null, snapshot text not null default '',
  at timestamptz not null default now(), running boolean not null default true, bytes bigint not null default 0, added bigint not null default 0,
  has jsonb not null default '{}', failed text[] not null default '{}', error text not null default '');
create index if not exists backups_user on backups(user_id, at);

-- where a website's files come from, and each time they came
create table if not exists site_git (
  site_id bigint primary key references sites(id) on delete cascade, url text not null, branch text not null, folder text not null default '',
  command text not null default '', node_command text not null default '', auto boolean not null default true, hook text not null unique,
  seen text not null default '', checked_at timestamptz, error text not null default '');
create table if not exists deploys (
  id bigserial primary key, site_id bigint not null references sites(id) on delete cascade, at timestamptz not null default now(), who text not null,
  commit text not null default '', author text not null default '', message text not null default '', running boolean not null default true,
  ok boolean not null default false, ms bigint not null default 0, output text not null default '');
create index if not exists deploys_site on deploys(site_id, id);
create unique index if not exists deploys_one on deploys(site_id) where running;

-- what runs beside a website: a Redis-type cache and commands that never stop
alter table sites add column if not exists redis boolean not null default false;
create table if not exists workers (
  id bigserial primary key, site_id bigint not null references sites(id) on delete cascade, name text not null, command text not null,
  enabled boolean not null default true);

-- accounts brought over from cPanel
create table if not exists imports (
  id bigserial primary key, user_id bigint not null references users(id) on delete cascade, at timestamptz not null default now(),
  file text not null, state text not null default 'reading' check (state in ('reading','ready','running','done','failed')),
  step text not null default '', found jsonb not null default '{}', report jsonb not null default '[]', error text not null default '');
create unique index if not exists imports_one on imports(user_id) where state in ('reading','running');
