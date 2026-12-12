-- A 6-digit code for the same link token, for a phone that cannot scan the QR.
-- Same row, same lifetime: using either the token or the code spends both.
ALTER TABLE link_tokens ADD COLUMN code_hash TEXT;
CREATE INDEX idx_link_tokens_code ON link_tokens(code_hash);
