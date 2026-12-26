# Contributing

Thank you for helping. You do not need to write code: a clear report from a test server is just as useful.

## Report a problem or suggest something

Open an [issue](https://github.com/marwan1496/cloud-host-manager/issues/new/choose). Remove passwords, real domains and customer data from logs first. **Report security problems privately**, as [SECURITY.md](SECURITY.md) explains.

## Good places to start

- Install it on a spare server and report what breaks. The untested parts are under [Not done yet](docs/GUIDE.md#not-done-yet).
- Forwarded email addresses
- Import from a real cPanel backup
- Translations of the screens, which are only in English now

For a large change, open an issue first, so nobody does the work twice.

## Change the code

You need Go 1.27 and Node.js 24. `./build.sh` makes `release/hosting-panel-install.sh`.

| Folder | What is in it |
| --- | --- |
| `web/` | The screens (React, TypeScript, shadcn/ui) |
| `cmd/paneld/` | The API. It has no root rights |
| `cmd/agent/` | The root jobs. It accepts only a fixed list of checked jobs, never a shell command |
| `deploy/install.sh` | The installer |
| `docker/` | The container for a laptop. Copy the built installer into it first |
| `test/` | Full tests, one file per part |

Before a pull request, run:

```bash
./build.sh
go vet ./... && go test ./...
(cd web && npm run lint)
```

The full tests change the server they run on. Run them as root on a **test** server only:

```bash
python3 test/e2e.py panel.example.com owner PASSWORD --limits
```

If you add or update a dependency, run `python3 tools/third-party.py` too. A new dependency needs a license that fits AGPL-3.0, such as MIT, BSD, Apache-2.0 or GPL-3.0.

Keep each pull request to one change, and say how you tested it.

## License of your contribution

Your contribution is published under the same license as the project: AGPL-3.0 with the additional terms in [NOTICE](NOTICE). You keep the copyright in what you wrote. Only send work that you have the right to share.
