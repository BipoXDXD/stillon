-- +goose Up
-- Canal Slack (Incoming Webhook) em notif_channels.
SET LOCAL lock_timeout = '5s';

ALTER TABLE notif_channels
    DROP CONSTRAINT notif_channels_kind_check,
    ADD CONSTRAINT notif_channels_kind_check
        CHECK (kind IN ('discord', 'email', 'webhook', 'slack'));

-- +goose Down
SET LOCAL lock_timeout = '5s';

ALTER TABLE notif_channels
    DROP CONSTRAINT notif_channels_kind_check,
    ADD CONSTRAINT notif_channels_kind_check
        CHECK (kind IN ('discord', 'email', 'webhook'));
