-- +goose Up
ALTER TABLE batches ADD COLUMN reversed_at timestamptz;
ALTER TABLE audit ADD COLUMN result text NOT NULL DEFAULT 'OK';

-- Permanent ledgers retain their original entries, including after reversals.
-- +goose StatementBegin
CREATE FUNCTION immutable_ledger() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'ledger entries are append-only';
END;
$$;
-- +goose StatementEnd
CREATE TRIGGER ledger_keep_history BEFORE UPDATE OR DELETE ON ledger
FOR EACH ROW EXECUTE FUNCTION immutable_ledger();
