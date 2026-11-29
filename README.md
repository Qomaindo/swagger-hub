# Swagger Hub

Swagger Hub keeps the API docs for many projects in one place. Import a Postman Collection (v2.x), an OpenAPI 3 file or a Swagger 2.0 file and you get Swagger-style docs for that project, with its own environments and a Try It Out runner.

Built with Go (Gin, pgx), PostgreSQL, server-rendered HTML, Tailwind CSS and plain JS modules. Templates and static files are embedded in the binary.

![User flow](docs/flowchart.svg)

## Features

- **Import** a file or pasted JSON, preview what was found, then create a project or re-import into an existing one. Edited environment values survive a re-import, and you choose whether hand-edited endpoints are kept.
- **API List** with endpoints grouped by folder or tag, filters, deep links (`/projects/1#ep-12`) and a resizable three-column layout.
- **Try It Out** through the server, with `{{variables}}`, dynamic values like `{{$guid}}`, Pretty/Raw views, and **Copy as cURL**. The last 20 requests per endpoint are kept in your own history.
- **Login helper** per environment: point it at the login endpoint and the token path, and Try It Out gets a **Get token** button. On a 401 it offers to fetch a new token and retry. The token stays in the browser tab.
- **Environments** with a base URL, variables (secrets masked for viewers) and default headers. Postman environment exports can be imported or merged.
- **Edit endpoints** by hand, and **export** any project as OpenAPI 3 JSON.
- **Changes** tab: what each import added, removed or changed, with breaking changes marked. **Activity** tab: who changed what.
- **Shared links**: share a Try It Out response as a read-only page (`/s/<token>`) for 1 hour up to 30 days. Sensitive headers and secret values are hidden before it is saved, and links can be revoked.
- **ngrok plugin** for shared links when the app runs on a laptop. The tunnel only serves `/s/` pages.
- **Users and members**: projects are private. Admins add people to a project as Viewer or Editor.
- **Forgot password** by email when SMTP is configured.
- Search with `Ctrl K` or `/`, collapsible sidebar with `Ctrl B`.

### Roles

Users only see the projects they are members of. Admins see all of them.

| In a project | Viewer | Editor | Admin |
|---|:-:|:-:|:-:|
| Read docs, Try It Out, export, share a response | yes | yes | yes |
| See secret values | | yes | yes |
| Edit endpoints, environments, re-import | | yes | yes |
| Delete the project, manage members | | | yes |

The account role (User List) also matters: Developers and Admins can create projects, and only Admins manage users, connect ngrok and revoke other people's links.

## Getting started

You need Go 1.26+, PostgreSQL 14+ and the Tailwind CSS standalone CLI v3.4.

1. Copy the config and fill in at least `DATABASE_URL` and `JWT_SECRET` (32+ random characters).

   ```powershell
   Copy-Item .env.example .env
   ```

2. Build the CSS. `web/static/css/app.css` is not committed, and it has to exist before `go build` because the binary embeds `web/static`.

   ```sh
   make tailwind css
   ```

   On Windows without `make`, download the CLI and run it:

   ```powershell
   New-Item -ItemType Directory -Force bin | Out-Null; Invoke-WebRequest -Uri https://github.com/tailwindlabs/tailwindcss/releases/download/v3.4.19/tailwindcss-windows-x64.exe -OutFile bin/tailwindcss.exe
   ```

   ```powershell
   bin/tailwindcss.exe -c web/tailwind/tailwind.config.js -i web/tailwind/input.css -o web/static/css/app.css --minify
   ```

3. Start the server. It runs pending migrations and seeds demo data into an empty database.

   ```powershell
   go run ./cmd/server
   ```

   `-migrate` only runs migrations, `-seed` migrates and seeds, then both exit.

4. Open <http://localhost:8080>. `GET /healthz` returns `{"database":"ok","ok":true}`, or 503 if the database is down.

For a production setup behind nginx, see [docs/deploy.md](docs/deploy.md).

### Configuration

| Variable | Default | |
|---|---|---|
| `DATABASE_URL` | required | PostgreSQL connection string |
| `JWT_SECRET` | required | Signs the session cookie (sessions last 7 days) |
| `APP_ENV` | `development` | `production` serves the embedded files, sets the `Secure` cookie flag and puts Gin in release mode |
| `PORT` | `8080` | |
| `TRUSTED_PROXIES` | | IPs or CIDRs of reverse proxies, e.g. `127.0.0.1` for nginx on the same host. Needed behind a proxy, otherwise every client shares one login rate limit |
| `PUBLIC_BASE_URL` | | Public address of the server. Used for shared links and reset emails |
| `PROXY_TIMEOUT` | `30s` | Timeout for one Try It Out request |
| `PROXY_ALLOW_PRIVATE` | `true` | Allow Try It Out to call localhost and private networks |
| `PROXY_RATE_LIMIT` | `120` | Try It Out requests per user per minute, `0` to disable |
| `SMTP_HOST`, `SMTP_PORT`, `SMTP_TLS`, `SMTP_USERNAME`, `SMTP_PASSWORD`, `SMTP_FROM` | port `587`, `starttls` | Mail server for reset emails. Off while `SMTP_HOST` is empty. `SMTP_TLS` is `starttls`, `tls` or `none` |
| `SEED_ADMIN_PASSWORD` | | Password for the demo accounts, used on first start |
| `TEST_DATABASE_URL` | | Database for the DB-backed tests |

### Demo data

On the first start the server creates `admin@swaggerhub.local`, `dev@swaggerhub.local` and `viewer@swaggerhub.local`, all with `SEED_ADMIN_PASSWORD` (`admin12345` if it's empty in development; in production the server refuses to start on an empty database without it), plus three sample projects whose environments point at `https://httpbin.org/anything`. Change the passwords after you log in. The sample files are served at `/samples/` if you want to try importing them.

The `DATABASE_URL` user needs to create tables in its schema. The `TEST_DATABASE_URL` user also needs `CREATE` on the database, because every test run makes its own `test_<random>` schema and drops it afterwards.

## Security notes

Browsers block most cross-origin API calls, so Try It Out goes through `POST /api/v1/proxy`. That means any signed-in user can make the server send requests. To limit what that can reach:

- Cloud metadata and link-local addresses are always blocked (`169.254.0.0/16`, `fe80::/10`, `100.100.100.200` and friends).
- `PROXY_ALLOW_PRIVATE=false` also blocks loopback and private ranges. Use it on any server that sits next to internal services. The default `true` is meant for running it on your own machine.
- Addresses are checked after DNS resolution and again on every redirect (max 5). Responses are capped at 5 MB.
- Requests are rate limited per user, and logs only keep scheme, host and path.

Shared links are built on the server from its own copy of the response, only a SHA-256 of the token is stored, and the pages send `noindex` and `Referrer-Policy: no-referrer`. Redaction only knows the usual places secrets live, so check a response before sharing it.

Login is rate limited, state-changing API calls need an `X-Requested-With` header, the session cookie is `HttpOnly` and `SameSite=Lax`, and pages use a strict CSP. Fonts and icons are self-hosted.

## Tests

```powershell
go vet ./...
```

```powershell
go test ./...
```

Tests that need a database are skipped unless `TEST_DATABASE_URL` is set.

Browser tests use Playwright and also need `TEST_DATABASE_URL`:

```powershell
npm install
```

```powershell
npx playwright install --only-shell chromium
```

```powershell
npm run e2e
```

`cmd/e2eserver` runs the app on `127.0.0.1:8091` against a throwaway schema that is dropped afterwards. `npm run e2e:report` opens the last report.

## Layout

```
cmd/server         entry point
cmd/e2eserver      app on a throwaway schema for the browser tests
internal/auth      passwords, sessions, middleware, rate limits
internal/changelog diff between imports
internal/config    environment variables
internal/db        connection pool and migrations
internal/handlers  JSON API and pages
internal/importer  Postman / OpenAPI / Swagger parsing and export
internal/mail      SMTP
internal/proxy     Try It Out proxy and address guard
internal/secretbox encryption for stored secrets
internal/service   import in one transaction
internal/store     SQL queries
internal/tunnel    ngrok tunnel
migrations         SQL migrations
seed               demo users and projects
web                templates, JS, Tailwind source
e2e                Playwright tests
```

## Known limitations

- Users can be deactivated but not deleted.
- Files containing NUL (`\u0000`) characters are rejected, since PostgreSQL can't store them.

## License

[MIT](LICENSE)
