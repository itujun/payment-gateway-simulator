# Jalankan dari backend/. DATABASE_URL dibaca dari ../.env; tanpa file itu (mis. CI) dipakai environment.
-include ../.env

MIGRATIONS_DIR := db/migrations
MIGRATE := migrate -path $(MIGRATIONS_DIR) -database "$(DATABASE_URL)"

.PHONY: lint test migrate-up migrate-down migrate-version migrate-create

# Perintah yang sama dijalankan CI (.github/workflows/ci.yml).
lint:
	golangci-lint run ./...

test:
	go test -race ./...

# Tanpa n: semua migration yang belum jalan. Contoh: make migrate-up n=2
migrate-up:
	@$(MIGRATE) up $(n)

# Tanpa n: satu langkah, supaya tidak terhapus semua karena salah ketik. Contoh: make migrate-down n=2
migrate-down:
	@$(MIGRATE) down $(or $(n),1)

migrate-version:
	@$(MIGRATE) version

# Contoh: make migrate-create name=create_refresh_tokens
migrate-create:
	migrate create -ext sql -dir $(MIGRATIONS_DIR) -seq $(name)
