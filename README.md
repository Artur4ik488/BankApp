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

To enable admin access, set `ADMIN_USERNAME` and `ADMIN_PASSWORD` in `.env`. New passwords use 15–128 characters, and spaces between words are allowed. The customer signup form asks you to confirm your password. Use the eye button to check either entry.

BankApp builds its connection URL from `POSTGRES_DB`, `POSTGRES_USER`, and `POSTGRES_PASSWORD`. `POSTGRES_HOST` and `POSTGRES_PORT` default to `localhost` and `5433`. A standalone `DATABASE_URL` is also supported when those PostgreSQL variables are not set. Database migrations run automatically when the application starts, including for an existing BankApp database.

The application listens on `127.0.0.1:8080` by default. Set `HOST` or `PORT` to override either value.

Go applies the SQL files in `migrations/` on startup, for both new and existing databases. Open [http://localhost:8080](http://localhost:8080) after the application starts.

For a quick temporary demo without Docker or PostgreSQL:

```sh
BANKAPP_STORE=memory go run .
```

The in-memory mode clears users and bank accounts when the application stops.

## Features

- Responsive account dashboard for desktop and mobile
- Registration and password login with PBKDF2-SHA256 password hashing
- HTTP-only, same-site session cookies with server-side session storage
- Create and list user-owned bank accounts
- Withdraw from your own accounts and transfer between them
- Find another user by their exact username and review the transfer before sending
- Customer profiles with name and customer ID, a preferred receiving account, and saved transfer receipts
- Retry-safe transfers backed by PostgreSQL
- Recent activity for incoming and outgoing transfers, credits, and withdrawals
- Server-enforced account ownership: users cannot access other users' accounts
- Admin panel for finding accounts by ID, renaming them, adding demo funds, and closing empty accounts
- Admin user directory with search by username, name, or user ID. Customers appear as soon as they register, including those with no bank accounts.
- Persistent admin audit history and a list of recent server errors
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
| `PUT` | `/api/profile` | Save first, optional middle, and last names |
| `GET/PUT` | `/api/receiving-account` | Read or set the preferred receiving account |
| `GET` | `/api/accounts` | List customer-owned accounts |
| `POST` | `/api/accounts` | Create an account owned by the signed-in user |
| `GET` | `/api/accounts/{id}` | Get an authorized account |
| `POST` | `/api/accounts/{id}/withdraw` | Withdraw money |
| `GET` | `/api/activity` | List the signed-in customer’s latest 50 balance changes |
| `POST` | `/api/transfers` | Transfer between your own accounts |
| `GET` | `/api/recipients/{username}` | Check whether a username can receive money |
| `POST` | `/api/transfers/recipient` | Send from an owned account to another user |
| `GET` | `/api/transfers/receipts/{reference}` | Retrieve a receipt as its sender |
| `GET` | `/api/admin/users` | List registered users (admin only) |
| `GET` | `/api/admin/accounts` | List all accounts (admin only) |
| `DELETE` | `/api/admin/accounts/{id}` | Close an empty account (admin only) |
| `PATCH` | `/api/admin/accounts/{id}` | Rename an account (admin only) |
| `POST` | `/api/admin/accounts/{id}/credit` | Add demo funds to an account (admin only) |
| `GET` | `/api/admin/audit` | View recent applied and rejected management actions |
| `GET` | `/api/admin/errors` | View recent HTTP 5xx errors since this process started |

API amounts are integer cents. For example, `2500` represents `$25.00`.

To try a transfer between your own accounts, sign in as a regular customer and create two accounts. Sign in as an admin and use **Admin panel → Add balance** to fund one. Sign back in as the customer, select **Transfer → My accounts**, and choose the funded account as the source.

To send to someone else, choose **Another user** and enter the recipient’s exact username. The recipient needs a first and last name in **Overview → Customer profile** and at least one bank account. Customers can choose a preferred receiving account in **Accounts**. Until they choose one, BankApp uses their oldest active account. Review shows the username, self-reported name, customer ID, and receiving account ID.

Both transfer endpoints require an `Idempotency-Key` header of 16–80 characters (letters, digits, hyphens, or underscores). Generate one per transfer and reuse it with the original body when retrying. The username transfer body also includes the reviewed `recipient_id`, `to_account_id`, and `reviewed_name` from the lookup. A retry of a committed transfer returns the same receipt. An identical key with different transfer details returns HTTP 409.

Activity is recorded for new balance changes from this version onwards. PostgreSQL saves both sides of a transfer in the same transaction as the balance changes.

Admin credit, rename, and close requests require a `reason`. Closing also requires `confirm_account_id` to match the URL ID. Changes apply only through these actions. Recent server errors show the route, HTTP status, and time.

## Authorization model

- Passwords are never stored directly. BankApp stores salted PBKDF2-SHA256 hashes.
- Authentication uses a random session token in an HTTP-only, `SameSite=Strict` cookie; only the token hash is stored server-side.
- New usernames use letters A–Z, digits, underscores, and hyphens. The database enforces uniqueness regardless of case. Profile names are separate and may be shared by multiple customers.
- Login and registration requests are rate limited. Set `BANKAPP_SECURE_COOKIES=true` when serving the app through an HTTPS proxy.
- A standard user can list and manage their own accounts. Username lookup reveals only the recipient’s username, and a cross-user transfer returns the updated sender account and the recipient’s username.
- Administrators have a management-only session. They can view users and accounts, credit demo funds, and close empty accounts. Customer sessions handle account creation, transfers, and withdrawals.
- Accounts created before ownership was added remain visible in the admin inventory. New registrations receive the customer role.

## Troubleshooting

- **Testing signup and admin access together:** keep the admin panel open and register the customer in a private window or another browser profile. Tabs in the same profile share a session. The **Registered users** list refreshes automatically while the admin panel is visible, and **Refresh users** updates it on demand.
- **Port already in use:** stop the previous BankApp process with `Ctrl+C`, or run `PORT=8081 go run .`.
- **Database authentication failed:** use the password currently set on the PostgreSQL role. Updating `POSTGRES_PASSWORD` in `.env` does not reset a role in an existing data directory.
- **Database is unavailable:** run `docker compose up -d --wait` and confirm that `docker compose ps` reports PostgreSQL as healthy.
- **Temporary demo:** run `BANKAPP_STORE=memory go run .` to use BankApp without PostgreSQL. Data is cleared when the process stops.

## Test

```sh
go test ./...
go test -race ./...
go vet ./...
```

PostgreSQL integration tests run when `TEST_DATABASE_URL` is set and otherwise skip automatically. GitHub Actions supplies a dedicated PostgreSQL service and runs the complete integration suite.
