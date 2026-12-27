-- +goose Up
CREATE TABLE operators (
    id bigserial PRIMARY KEY,
    username text NOT NULL UNIQUE,
    password_hash text NOT NULL,
    admin boolean NOT NULL DEFAULT false,
    parent_id bigint REFERENCES operators(id),
    disabled boolean NOT NULL DEFAULT false,
    permissions text[] NOT NULL DEFAULT '{}',
    scope text NOT NULL DEFAULT 'self' CHECK (scope IN ('self','direct','tree')),
    rate_bp integer NOT NULL DEFAULT 10000 CHECK (rate_bp BETWEEN 1 AND 10000),
    balance bigint NOT NULL DEFAULT 0 CHECK (balance >= 0),
    share_margin boolean NOT NULL DEFAULT false,
    note text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now(),
    CHECK (id <> parent_id)
);
CREATE INDEX operators_parent ON operators(parent_id,id);

CREATE TABLE console_sessions (
    token_hash bytea PRIMARY KEY,
    operator_id bigint NOT NULL REFERENCES operators(id),
    csrf text NOT NULL,
    valid_until timestamptz NOT NULL
);
CREATE INDEX console_operator ON console_sessions(operator_id);

CREATE TABLE apps (
    id bigserial PRIMARY KEY,
    code text UNIQUE NOT NULL,
    name text NOT NULL,
    status text NOT NULL CHECK (status IN ('normal','free','stopped')),
    policy jsonb NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE agent_apps (
    agent_id bigint NOT NULL REFERENCES operators(id),
    app_id bigint NOT NULL REFERENCES apps(id),
    PRIMARY KEY (agent_id,app_id)
);
CREATE TABLE denylist (
    id bigserial PRIMARY KEY,
    app_id bigint NOT NULL REFERENCES apps(id),
    kind text NOT NULL CHECK (kind IN ('ip','device')),
    value text NOT NULL,
    reason text NOT NULL DEFAULT '',
    expires_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE(app_id,kind,value)
);

CREATE TABLE subjects (
    id bigserial PRIMARY KEY,
    app_id bigint NOT NULL REFERENCES apps(id),
    username text NOT NULL,
    kind text NOT NULL DEFAULT 'account' CHECK (kind IN ('account','single')),
    password_hash text NOT NULL DEFAULT '',
    owner_id bigint REFERENCES operators(id),
    frozen boolean NOT NULL DEFAULT false,
    points bigint NOT NULL DEFAULT 0 CHECK (points >= 0),
    note text NOT NULL DEFAULT '',
    registered_device text NOT NULL DEFAULT '',
    registered_ip text NOT NULL DEFAULT '',
    user_data text NOT NULL DEFAULT '',
    trial_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE(app_id,username),
    UNIQUE(app_id,id)
);
CREATE INDEX subjects_owner ON subjects(owner_id,id);
CREATE INDEX subjects_reg ON subjects(app_id,registered_device,created_at);

CREATE TABLE grants (
    subject_id bigint NOT NULL REFERENCES subjects(id),
    feature text NOT NULL,
    issued_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    expires_at timestamptz NOT NULL,
    source text NOT NULL,
    PRIMARY KEY(subject_id,feature)
);
CREATE INDEX grants_expiry ON grants(feature,expires_at);

CREATE TABLE devices (
    subject_id bigint NOT NULL REFERENCES subjects(id),
    device text NOT NULL,
    bound_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY(subject_id,device)
);
CREATE TABLE sessions (
    id bigserial PRIMARY KEY,
    subject_id bigint NOT NULL,
    app_id bigint NOT NULL,
    token_hash bytea NOT NULL UNIQUE,
    device text NOT NULL,
    ip text NOT NULL,
    version text NOT NULL,
    valid_until timestamptz NOT NULL,
    revoked_at timestamptz,
    last_seen timestamptz NOT NULL DEFAULT clock_timestamp(),
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    FOREIGN KEY(app_id,subject_id) REFERENCES subjects(app_id,id)
);
CREATE INDEX sessions_active ON sessions(subject_id,valid_until) WHERE revoked_at IS NULL;
CREATE INDEX sessions_app ON sessions(app_id,valid_until) WHERE revoked_at IS NULL;

CREATE TABLE point_events (
    id bigserial PRIMARY KEY,
    subject_id bigint NOT NULL REFERENCES subjects(id),
    amount bigint NOT NULL,
    balance bigint NOT NULL,
    reason text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX point_subject ON point_events(subject_id,id);

CREATE TABLE plans (
    id bigserial PRIMARY KEY,
    app_id bigint REFERENCES apps(id),
    name text NOT NULL,
    kind text NOT NULL CHECK (kind IN ('recharge','single','wallet')),
    prefix text NOT NULL DEFAULT '',
    features jsonb NOT NULL,
    points bigint NOT NULL DEFAULT 0 CHECK (points >= 0),
    price bigint NOT NULL CHECK (price >= 0),
    wallet_value bigint NOT NULL DEFAULT 0,
    enabled boolean NOT NULL DEFAULT true,
    updated_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    CHECK ((kind='wallet' AND app_id IS NULL AND wallet_value>0) OR
           (kind<>'wallet' AND app_id IS NOT NULL AND wallet_value=0))
);
CREATE TABLE agent_prices (
    agent_id bigint NOT NULL REFERENCES operators(id),
    plan_id bigint NOT NULL REFERENCES plans(id),
    price bigint CHECK (price > 0),
    disabled boolean NOT NULL DEFAULT false,
    PRIMARY KEY(agent_id,plan_id)
);
CREATE TABLE batches (
    id bigserial PRIMARY KEY,
    issuer_id bigint NOT NULL REFERENCES operators(id),
    app_id bigint REFERENCES apps(id),
    plan_id bigint NOT NULL REFERENCES plans(id),
    snapshot jsonb NOT NULL,
    quantity integer NOT NULL CHECK(quantity > 0),
    unit_price bigint NOT NULL CHECK(unit_price >= 0),
    total bigint NOT NULL CHECK (total = unit_price * quantity),
    margin bigint NOT NULL DEFAULT 0,
    parent_id bigint REFERENCES operators(id),
    note text NOT NULL DEFAULT '',
    delivery bytea,
    download_until timestamptz NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX batches_issuer ON batches(issuer_id,id);
CREATE INDEX batches_app ON batches(app_id,created_at);
CREATE TABLE cards (
    id bigserial PRIMARY KEY,
    batch_id bigint NOT NULL REFERENCES batches(id),
    code_hash bytea NOT NULL UNIQUE,
    tail text NOT NULL,
    status text NOT NULL DEFAULT 'new' CHECK (status IN ('new','used','void')),
    created_at timestamptz NOT NULL DEFAULT now(),
    replaced_from bigint UNIQUE REFERENCES cards(id),
    void_reason text NOT NULL DEFAULT ''
);
CREATE INDEX cards_batch ON cards(batch_id,status);
CREATE TABLE redemptions (
    card_id bigint PRIMARY KEY REFERENCES cards(id),
    subject_id bigint REFERENCES subjects(id),
    agent_id bigint REFERENCES operators(id),
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    CHECK (num_nonnulls(subject_id,agent_id)=1)
);
CREATE INDEX redemptions_user ON redemptions(subject_id,created_at);

CREATE TABLE ledger (
    id bigserial PRIMARY KEY,
    agent_id bigint NOT NULL REFERENCES operators(id),
    actor_id bigint NOT NULL REFERENCES operators(id),
    counterparty bigint REFERENCES operators(id),
    ref text NOT NULL,
    kind text NOT NULL,
    amount bigint NOT NULL CHECK(amount <> 0),
    balance bigint NOT NULL CHECK(balance >= 0),
    reason text NOT NULL DEFAULT '',
    batch_id bigint REFERENCES batches(id),
    reversed_id bigint UNIQUE REFERENCES ledger(id),
    created_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
CREATE INDEX ledger_agent ON ledger(agent_id,id);
CREATE INDEX ledger_ref ON ledger(ref);
CREATE TABLE requests (
    actor text NOT NULL,
    action text NOT NULL,
    request_key text NOT NULL,
    fingerprint bytea NOT NULL,
    result jsonb,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY(actor,action,request_key)
);
CREATE TABLE audit (
    id bigserial PRIMARY KEY,
    operator_id bigint REFERENCES operators(id),
    app_id bigint REFERENCES apps(id),
    subject_id bigint REFERENCES subjects(id),
    action text NOT NULL,
    target text NOT NULL,
    details text NOT NULL,
    ip text NOT NULL,
    request_id text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
CREATE INDEX audit_operator ON audit(operator_id,id);
CREATE INDEX audit_app ON audit(app_id,id);
CREATE INDEX audit_user ON audit(subject_id,id);

CREATE TABLE jobs (
    id bigserial PRIMARY KEY,
    operator_id bigint NOT NULL REFERENCES operators(id),
    action text NOT NULL,
    resource text NOT NULL,
    total integer NOT NULL,
    done integer NOT NULL DEFAULT 0,
    failed integer NOT NULL DEFAULT 0,
    created_at timestamptz NOT NULL DEFAULT now(),
    finished_at timestamptz
);
CREATE TABLE job_items (
    job_id bigint NOT NULL REFERENCES jobs(id),
    target_id bigint NOT NULL,
    status text NOT NULL DEFAULT 'pending',
    error text NOT NULL DEFAULT '',
    result jsonb,
    PRIMARY KEY(job_id,target_id)
);
CREATE INDEX job_pending ON job_items(job_id,target_id) WHERE status='pending';
CREATE TABLE reconciliation (
    day date PRIMARY KEY,
    details jsonb NOT NULL,
    checked_at timestamptz NOT NULL DEFAULT now()
);
