-- Hanya hash token yang disimpan: isi tabel yang bocor tidak bisa dipakai untuk login.
CREATE TABLE refresh_tokens (
    id UUID PRIMARY KEY DEFAULT uuidv7(),
    user_id UUID NOT NULL REFERENCES users(id),
    token_hash TEXT NOT NULL UNIQUE,
    expires_at TIMESTAMPTZ NOT NULL,
    revoked BOOLEAN NOT NULL DEFAULT false,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Untuk mencabut semua token milik satu user (logout dari semua perangkat, deteksi token dicuri).
CREATE INDEX idx_refresh_tokens_user_id ON refresh_tokens(user_id);
