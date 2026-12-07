-- +goose Up
-- Sondas TCP e DNS em targets + breakdown de latência por fase (DNS, TCP, TLS,
-- TTFB) e error_kind/cause 'dns_mismatch' em checks e incidents.
-- lock_timeout de 5 s (como 00026): evita segurar fila de INSERTs em checks
-- caso uma transação longa esteja aberta.
SET LOCAL lock_timeout = '5s';

ALTER TABLE targets
    ADD COLUMN kind text NOT NULL DEFAULT 'http'
        CHECK (kind IN ('http', 'tcp', 'dns')),
    ADD COLUMN dns_record_type text
        CHECK (dns_record_type IN ('A', 'AAAA', 'CNAME', 'TXT', 'MX')),
    ADD COLUMN dns_expected text
        CHECK (char_length(dns_expected) <= 255),
    ADD CONSTRAINT targets_dns_record_type_kind
        CHECK ((kind = 'dns') = (dns_record_type IS NOT NULL)),
    ADD CONSTRAINT targets_http_only_fields
        CHECK (kind = 'http' OR (headers_enc IS NULL AND content_mode IS NULL)),
    ADD CONSTRAINT targets_dns_expected_only_dns
        CHECK (kind = 'dns' OR dns_expected IS NULL);

-- checks é particionada por mês: NOT VALID evita varredura sob ACCESS EXCLUSIVE,
-- preservando o padrão de 00026_targets_content_rule.sql.
ALTER TABLE checks
    ADD COLUMN dns_ms  int CHECK (dns_ms >= 0),
    ADD COLUMN tcp_ms  int CHECK (tcp_ms >= 0),
    ADD COLUMN tls_ms  int CHECK (tls_ms >= 0),
    ADD COLUMN ttfb_ms int CHECK (ttfb_ms >= 0),
    DROP CONSTRAINT checks_error_kind_check,
    ADD CONSTRAINT checks_error_kind_check
        CHECK (error_kind IN ('timeout', 'dns', 'tls', 'conn_refused', 'http_status', 'body_limit',
                              'blocked', 'unknown', 'content_mismatch', 'content_encoding', 'dns_mismatch')) NOT VALID;

ALTER TABLE incidents
    DROP CONSTRAINT incidents_cause_check,
    ADD CONSTRAINT incidents_cause_check
        CHECK (cause IN ('timeout', 'dns', 'tls', 'conn_refused', 'http_status', 'body_limit',
                         'blocked', 'unknown', 'heartbeat_late', 'heartbeat_failed',
                         'content_mismatch', 'content_encoding', 'dns_mismatch'));

-- +goose Down
SET LOCAL lock_timeout = '5s';
SELECT set_config('app.scope', 'prober', true);

UPDATE checks SET error_kind = 'unknown' WHERE error_kind = 'dns_mismatch';
UPDATE incidents SET cause = 'unknown' WHERE cause = 'dns_mismatch';

-- targets antes de checks, como no Up e no sondador (evita deadlock).
ALTER TABLE targets
    DROP CONSTRAINT targets_dns_expected_only_dns,
    DROP CONSTRAINT targets_http_only_fields,
    DROP CONSTRAINT targets_dns_record_type_kind,
    DROP COLUMN dns_expected,
    DROP COLUMN dns_record_type,
    DROP COLUMN kind;

ALTER TABLE checks
    DROP CONSTRAINT checks_error_kind_check,
    ADD CONSTRAINT checks_error_kind_check
        CHECK (error_kind IN ('timeout', 'dns', 'tls', 'conn_refused', 'http_status', 'body_limit',
                              'blocked', 'unknown', 'content_mismatch', 'content_encoding')) NOT VALID,
    DROP COLUMN ttfb_ms,
    DROP COLUMN tls_ms,
    DROP COLUMN tcp_ms,
    DROP COLUMN dns_ms;

ALTER TABLE incidents
    DROP CONSTRAINT incidents_cause_check,
    ADD CONSTRAINT incidents_cause_check
        CHECK (cause IN ('timeout', 'dns', 'tls', 'conn_refused', 'http_status', 'body_limit',
                         'blocked', 'unknown', 'heartbeat_late', 'heartbeat_failed',
                         'content_mismatch', 'content_encoding'));
