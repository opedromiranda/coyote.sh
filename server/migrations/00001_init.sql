-- +goose Up

-- One row per Apple Account that has opened the app.
create table accounts (
                          id                 bigint generated always as identity primary key,
                          app_transaction_id text        not null,
                          environment        text        not null check (environment in ('Production', 'Sandbox', 'Xcode')),
                          created_at         timestamptz not null default now(),
                          last_seen_at       timestamptz not null default now(),
                          banned_at          timestamptz,
                          ban_reason         text,
                          unique (environment, app_transaction_id)
);

-- One row per subscription chain. Renewals keep the same
-- original_transaction_id, so this row is updated, not added to.
create table subscriptions (
                               original_transaction_id text        primary key,
                               account_id              bigint      not null references accounts (id) on delete cascade,
                               product_id              text        not null,
                               environment             text        not null,
                               first_purchased_at      timestamptz not null,
                               expires_at              timestamptz not null,
                               revoked_at              timestamptz,
                               updated_at              timestamptz not null default now()
);
create index subscriptions_account_idx on subscriptions (account_id);

-- Subdomains kept for Pro accounts. The check is a lowercase DNS label,
-- so case can't create look-alike duplicates.
create table reservations (
                              subdomain  text        primary key
                                  check (subdomain ~ '^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$'),
    account_id bigint      not null references accounts (id) on delete cascade,
    created_at timestamptz not null default now()
);
create index reservations_account_idx on reservations (account_id);

-- Session tokens. Only a SHA-256 hash is stored, so a leaked database
-- can't be used to open tunnels.
create table sessions (
                          token_hash bytea       primary key,
                          account_id bigint      not null references accounts (id) on delete cascade,
                          created_at timestamptz not null default now(),
                          expires_at timestamptz not null
);
create index sessions_account_idx on sessions (account_id);
create index sessions_expires_idx on sessions (expires_at);

-- +goose Down
drop table sessions;
drop table reservations;
drop table subscriptions;
drop table accounts;
