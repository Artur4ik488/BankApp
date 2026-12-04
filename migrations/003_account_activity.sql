CREATE TABLE account_activity (
    id BIGSERIAL PRIMARY KEY,
    user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    account_id BIGINT NOT NULL,
    account_name TEXT NOT NULL,
    kind TEXT NOT NULL CHECK (kind IN ('credit', 'withdrawal', 'sent', 'received')),
    amount BIGINT NOT NULL CHECK (amount BETWEEN 1 AND 9000000000000000),
    created_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp()
);

CREATE INDEX account_activity_user_id_idx ON account_activity(user_id, id DESC);
CREATE INDEX accounts_user_id_id_idx ON accounts(user_id, id);
DROP INDEX IF EXISTS accounts_user_id_idx;

-- Guard new balances without rewriting balances that predate this limit.
ALTER TABLE accounts ADD CONSTRAINT accounts_balance_max
    CHECK (balance <= 9000000000000000) NOT VALID;
