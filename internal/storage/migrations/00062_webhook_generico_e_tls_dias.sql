-- +goose Up
-- Webhook genérico assinado (HMAC-SHA256) em notif_channels e antecedência
-- configurável de aviso TLS (7, 14 ou 30 dias) em targets.
SET LOCAL lock_timeout = '5s';

ALTER TABLE notif_channels
    DROP CONSTRAINT notif_channels_kind_check,
    ADD CONSTRAINT notif_channels_kind_check
        CHECK (kind IN ('discord', 'email', 'webhook')),
    ADD COLUMN signing_secret_enc bytea NULL,
    ADD CONSTRAINT notif_channels_signing_secret_only_webhook
        CHECK (kind = 'webhook' OR signing_secret_enc IS NULL);

ALTER TABLE targets
    ADD COLUMN tls_warn_days smallint NOT NULL DEFAULT 14
        CHECK (tls_warn_days IN (7, 14, 30));

-- +goose Down
SET LOCAL lock_timeout = '5s';

ALTER TABLE targets
    DROP COLUMN tls_warn_days;

ALTER TABLE notif_channels
    DROP CONSTRAINT notif_channels_signing_secret_only_webhook,
    DROP COLUMN signing_secret_enc,
    DROP CONSTRAINT notif_channels_kind_check,
    ADD CONSTRAINT notif_channels_kind_check
        CHECK (kind IN ('discord', 'email'));
