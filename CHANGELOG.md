# Changelog

Versions follow [Semantic Versioning](https://semver.org/). Each one can be downloaded under [Releases](https://github.com/marwan1496/cloud-host-manager/releases).

## 3.0.0-beta.3

Limits so that one customer cannot slow down the server.

**New**

- Packages limit the disk speed. The panel measures the server's disk and estimates a fair speed for each package, or you enter your own numbers
- MySQL and PostgreSQL databases count toward the storage of the package. When it is full, new rows are refused until there is space
- The shared MySQL and PostgreSQL servers have a limit for processor, memory and disk speed. Each database has at most 30 connections, and a query stops after two minutes
- A quarter of the memory (512 MB to 4 GB) stays free for the panel, email and the shared databases
- A new server has a package to start with, and you choose which package is the default

**When you update**

- Existing packages get the estimated disk speed. Choose **No limit** in a package to keep it as it was
- Accounts close to their storage limit can become full, because their databases count now
- MariaDB restarts once

**Known limits**

- Tested on one test server with a static website and both database types. WordPress and PHP websites were not tested with these limits yet
- Disk speed limits do not work in Docker or on ZFS
- Everything under 3.0.0-beta.1 still applies, including its known limits

## 3.0.0-beta.2

Two fixes to the screens. Everything under 3.0.0-beta.1 still applies, including its known limits.

**Fixed**

- On phones, the window with a new WordPress password no longer cuts off its copy buttons
- VS Code no longer shows "Cannot validate since a PHP installation could not be found" when you open a PHP file. This also applies to websites that already used VS Code, from the next time VS Code starts there

## 3.0.0-beta.1

The first public version. It is a beta for test servers, not for paying customers.

**In it**

- Websites: WordPress, Laravel, PHP, Node.js, Python and static HTML, each in its own container, on Nginx or Apache
- Email with webmail, spam filter and sending limits
- MySQL, PostgreSQL and MongoDB-type databases with their own management tools
- DNS zones, HTTPS, scheduled jobs, workers and a Redis-type cache
- VS Code, terminal, SSH, Git deploy and staging copies
- Nightly encrypted backups, with restore of a single website, database or mailbox
- Import from a cPanel backup
- Packages, resellers, staff roles, renewals, monitoring and visitor statistics
- An installer for Ubuntu 26.04, and a Docker setup to try it on a computer

**Known limits**

- Never used on a real public server with customers, and no outside security test
- HTTPS from the real Let's Encrypt and email to outside services are not tested yet
- No forwarded email addresses, and one server only

The full list is in the [guide](https://github.com/marwan1496/cloud-host-manager/blob/main/docs/GUIDE.md#not-done-yet).
