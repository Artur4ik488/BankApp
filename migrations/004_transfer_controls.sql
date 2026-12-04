ALTER TABLE users ADD COLUMN first_name TEXT NOT NULL DEFAULT '',
                  ADD COLUMN middle_name TEXT NOT NULL DEFAULT '',
                  ADD COLUMN last_name TEXT NOT NULL DEFAULT '';

CREATE UNIQUE INDEX accounts_owner_and_id_idx ON accounts(user_id, id);
DROP INDEX IF EXISTS accounts_user_id_id_idx;

CREATE TABLE receiving_accounts (
    user_id BIGINT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    account_id BIGINT NOT NULL,
    FOREIGN KEY (user_id, account_id) REFERENCES accounts(user_id, id) ON DELETE CASCADE
);

CREATE TABLE transfer_requests (
    user_id BIGINT NOT NULL REFERENCES users(id),
    request_key TEXT NOT NULL,
    signature TEXT NOT NULL,
    reference TEXT NOT NULL UNIQUE,
    result JSONB,
    PRIMARY KEY (user_id, request_key)
);

ALTER TABLE account_activity ADD COLUMN receipt_reference TEXT NOT NULL DEFAULT '';

CREATE TABLE admin_audit (
    id BIGSERIAL PRIMARY KEY,
    actor_id BIGINT NOT NULL REFERENCES users(id),
    username TEXT NOT NULL,
    account_id BIGINT NOT NULL,
    action TEXT NOT NULL CHECK (action IN ('credit', 'rename', 'close')),
    reason TEXT NOT NULL,
    outcome TEXT NOT NULL,
    amount BIGINT NOT NULL,
    account_name TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp()
);
