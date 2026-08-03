-- Wallet schema. Money is integer paise; no floats anywhere.
CREATE TABLE IF NOT EXISTS accounts (
    id      VARCHAR(64) PRIMARY KEY,
    balance BIGINT      NOT NULL DEFAULT 0
) ENGINE = InnoDB;

CREATE TABLE IF NOT EXISTS transactions (
    id              VARCHAR(64)  PRIMARY KEY,
    account_id      VARCHAR(64)  NOT NULL,
    kind            ENUM ('credit', 'debit', 'refund') NOT NULL,
    amount          BIGINT       NOT NULL,
    refunds_txn_id  VARCHAR(64)  NULL,
    refunded        BOOL         NOT NULL DEFAULT FALSE,
    idempotency_key VARCHAR(128) NULL,
    created_at      DATETIME(6)  NOT NULL,
    UNIQUE KEY uq_idempotency_key (idempotency_key),
    KEY idx_account (account_id),
    KEY idx_refunds (refunds_txn_id),
    CONSTRAINT fk_txn_account FOREIGN KEY (account_id) REFERENCES accounts (id)
) ENGINE = InnoDB;
