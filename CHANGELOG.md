# Changelog

Versions follow [Semantic Versioning](https://semver.org/). Each one can be downloaded under [Releases](https://github.com/marwan1496/cloud-host-manager/releases).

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
