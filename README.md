# YTDLP Web

Private web queue for downloading YouTube videos through `yt-dlp`: paste a URL, watch the progress, fetch the file.

For localhost, a LAN or a VPN; never exposed to the public Internet.
One Go program, standard library only, no cgo.


## Layout

- `main.go`, `web.go`, `pages.go`, `page.css`: The server, its routes and pages.
- `downloads.go`, `ytdlp.go`: The job queue and the `yt-dlp` runs.
- `auth.go`, `password.go`, `oidc.go`: PBKDF2 password login, HTTP Basic, optional OpenID Connect.
- `store.go`: One checksummed JSON file: download cache, sessions, pending sign-ins.
- `audit.go`, `status.go`: `audit-public`, and the status envelope at `/.well-known/linuxmice/component`.
- `importer.go`: One-time import from the earlier Rust version's SQLite database.
- `archive/rust/`: That Rust version, kept buildable.
- `docs/`: [Configuration and storage](docs/configuration.md), [architecture](docs/architecture.md); security notes in [docs-security.md](docs-security.md).


## Status

| Check                                 | Linux |
|---------------------------------------|-------|
| `go vet`, `go test`, `audit-public`   | Y     |

One download at a time by default; a run past two hours is killed.
OpenID Connect sign-in is early: keep the local password as a way back in.


## Use

```sh
go build -o ytdlp-web .
printf '%s' 'PASSWORD' | ./ytdlp-web hash-password --stdin
YTDLP_WEB_PASSWORD_HASH='$pbkdf2-sha256$...' YTDLP_WEB_COOKIE_SECRET=$(openssl rand -hex 32) ./ytdlp-web serve
```

It listens on `127.0.0.1:8790`. `YTDLP_WEB_AUTH_DISABLED=1` turns sign-in off for local development.

| Command | Does |
|---------|------|
| `serve` | Runs the web queue. |
| `hash-password --stdin` | Prints a PBKDF2-SHA256 hash for `YTDLP_WEB_PASSWORD_HASH`. |
| `audit-public` | Checks the repository for files that must not be public. |
| `import-sqlite --from COPY` | Imports a copy of the Rust version's database; never overwrites a store. |

Main settings: `YTDLP_WEB_BIND`, `YTDLP_WEB_DOWNLOAD_DIR` (`data/downloads`), `YTDLP_WEB_YTDLP` (`yt-dlp`), `YTDLP_WEB_MAX_ACTIVE` (`1`), `YTDLP_WEB_PASSWORD_HASH`, `YTDLP_WEB_COOKIE_SECRET`.
All of them, OpenID Connect and the store format: [docs/configuration.md](docs/configuration.md).


## Check

```sh
gofmt -l . && go vet ./... && go test ./...
go run . audit-public
```


## License

MIT, see [LICENSE](LICENSE).
