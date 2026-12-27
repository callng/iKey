-- +goose Up
CREATE TABLE agent_bulletin (
    singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
    body text NOT NULL DEFAULT '' CHECK (char_length(body) <= 1000)
);
INSERT INTO agent_bulletin DEFAULT VALUES;
