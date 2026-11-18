# Jalankan dari backend/. DATABASE_URL dibaca dari ../.env; tanpa file itu (mis. CI) dipakai environment.
-include ../.env

MIGRATIONS_DIR := db/migrations
MIGRATE := migrate -path $(MIGRATIONS_DIR) -database "$(DATABASE_URL)"

.PHONY: lint test test-integration docs migrate-up migrate-down migrate-version migrate-create

# Perintah yang sama dijalankan CI (.github/workflows/ci.yml).
lint:
	golangci-lint run ./...

test:
	go test -race ./...

# Unit test + integration test ke PostgreSQL asli (build tag integration). Butuh Docker menyala:
# testcontainers-go menjalankan container postgres:18-alpine sendiri, tidak memakai DB di .env.
# Timeout supaya test yang macet (mis. deadlock) gagal, bukan menggantung.
test-integration:
	go test -race -tags=integration -timeout 5m ./...

# Dokumentasi API dari anotasi swag di handler. swag dikunci versinya lewat baris tool di go.mod.
# swag fmt merapikan kolom anotasi; init menulis ulang internal/apidocs (jangan diedit manual).
# CI menjalankan target ini lalu gagal bila ada file yang berubah.
SWAG_DIRS := ./internal/handler/http,./internal/apierror

docs:
	go tool swag fmt -g doc.go -d $(SWAG_DIRS)
	go tool swag init -q -g doc.go -d $(SWAG_DIRS) -o ./internal/apidocs --outputTypes go,json --requiredByDefault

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
