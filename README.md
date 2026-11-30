# BankApp

BankApp is a small full-stack banking dashboard built with Go, PostgreSQL, and plain HTML/CSS/JavaScript. It supports user registration, password login, account ownership, role-based administration, and atomic money operations through a service and repository architecture.

> BankApp is an educational project demonstrating Go backend architecture, PostgreSQL transactions, concurrency control, authentication, role-based authorization, and HTTP API development. Its security model is intentionally simplified, it does not implement a complete financial ledger, and it should not be used in production.

Money is stored as an integer number of cents. For example, `25_00` in Go means 2,500 cents, or 25.00 in the chosen currency.

## Run the application

Requirements: Go, Docker, and Docker Compose.

```sh
test -f .env || cp .env.example .env
docker compose up -d --wait
set -a
source .env
set +a
go run .
```

Before the first run, replace `ADMIN_PASSWORD` in `.env` with a private password of at least 12 characters. `ADMIN_USERNAME` and `ADMIN_PASSWORD` bootstrap the administrator. New users created from the sign-up screen always receive the standard `user` role.

BankApp builds its connection URL from `POSTGRES_DB`, `POSTGRES_USER`, and `POSTGRES_PASSWORD`. `POSTGRES_HOST` and `POSTGRES_PORT` default to `localhost` and `5433`. A standalone `DATABASE_URL` is also supported when those PostgreSQL variables are not set. Database migrations run automatically when the application starts, including for an existing BankApp database.

The application listens on `127.0.0.1:8080` by default. Set `HOST` or `PORT` to override either value.

On a fresh PostgreSQL data directory, Docker also runs the SQL files in `migrations/`. Open [http://localhost:8080](http://localhost:8080) after the application starts.

For a quick temporary demo without Docker or PostgreSQL:

```sh
BANKAPP_STORE=memory go run .
```

The in-memory mode resets all accounts when the application stops.

## Features

- Responsive account dashboard for desktop and mobile
- Registration and password login with PBKDF2-SHA256 password hashing
- HTTP-only, same-site session cookies with server-side session storage
- Create and list user-owned bank accounts
- Deposit and withdraw money
- Transfer money atomically between accounts
- Server-enforced account ownership: users cannot access other users' accounts
- Admin panel for reviewing users and deleting accounts
- JSON API with validation and structured errors
- Graceful HTTP server shutdown
- Embedded frontend: the Go binary serves all web assets

## API

| Method | Route | Purpose |
| --- | --- | --- |
| `GET` | `/api/health` | Check service availability |
| `POST` | `/api/auth/register` | Register a standard user and start a session |
| `POST` | `/api/auth/login` | Sign in and start a session |
| `POST` | `/api/auth/logout` | End the current session |
| `GET` | `/api/auth/me` | Get the signed-in user |
| `GET` | `/api/accounts` | List owned accounts, or all accounts for an admin |
| `POST` | `/api/accounts` | Create an account owned by the signed-in user |
| `GET` | `/api/accounts/{id}` | Get an authorized account |
| `POST` | `/api/accounts/{id}/deposit` | Deposit money |
| `POST` | `/api/accounts/{id}/withdraw` | Withdraw money |
| `POST` | `/api/transfers` | Transfer between accounts |
| `DELETE` | `/api/accounts/{id}` | Delete an account (admin only) |
| `GET` | `/api/admin/users` | List registered users (admin only) |

API amounts are integer cents. For example, `2500` represents `$25.00`.

## Authorization model

- Passwords are never stored directly. BankApp stores salted PBKDF2-SHA256 hashes.
- Authentication uses a random session token in an HTTP-only, `SameSite=Strict` cookie; only the token hash is stored server-side.
- A standard user can list and manage only accounts where `user_id` matches their authenticated identity. Requests for another user's account return `404`.
- Administrators can list all users and accounts, operate on all accounts, and delete accounts. The public registration endpoint cannot create an administrator.
- The configured administrator claims legacy accounts created before ownership was added. Without admin environment variables, registration still works but the admin panel is unavailable.

## Troubleshooting

- **Port already in use:** stop the previous BankApp process with `Ctrl+C`, or run `PORT=8081 go run .`.
- **Database authentication failed:** update `POSTGRES_PASSWORD` in `.env`. Existing PostgreSQL data directories keep the password used when they were first created.
- **Database is unavailable:** run `docker compose up -d --wait` and confirm that `docker compose ps` reports PostgreSQL as healthy.
- **Temporary demo:** run `BANKAPP_STORE=memory go run .` to use BankApp without PostgreSQL. Data is cleared when the process stops.

## Test

```sh
go test ./...
go test -race ./...
go vet ./...
```

PostgreSQL integration tests run when `TEST_DATABASE_URL` is set and otherwise skip automatically. GitHub Actions supplies a dedicated PostgreSQL service and runs the complete integration suite.
