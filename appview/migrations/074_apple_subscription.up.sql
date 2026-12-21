-- An opaque token per Currents account. Never send the DID to StoreKit.
CREATE TABLE apple_account (
    did text PRIMARY KEY,
    token uuid NOT NULL UNIQUE DEFAULT gen_random_uuid()
);

CREATE TABLE apple_subscription (
    environment text NOT NULL CHECK (environment IN ('Sandbox','Production')),
    original_id text NOT NULL,
    token uuid NOT NULL REFERENCES apple_account(token) ON DELETE CASCADE,
    product_id text NOT NULL,
    transaction_id text NOT NULL,
    purchased_at timestamptz NOT NULL,
    expires_at timestamptz NOT NULL,
    revoked boolean NOT NULL,
    signed_at timestamptz NOT NULL,
    PRIMARY KEY (environment, original_id)
);
CREATE INDEX apple_subscription_token ON apple_subscription(token);

CREATE VIEW supporter_access AS
SELECT did, product_id, complimentary, 'Polar'::text AS provider FROM polar_subscription
WHERE status IN ('active', 'trialing', 'past_due')
UNION ALL
SELECT a.did, s.product_id, false, s.environment FROM apple_subscription s
JOIN apple_account a USING (token)
WHERE NOT s.revoked AND s.expires_at > now();
