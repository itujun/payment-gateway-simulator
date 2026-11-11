package postgres

import (
	"errors"

	"github.com/jackc/pgx/v5/pgconn"
)

// Kode SQLSTATE PostgreSQL untuk pelanggaran constraint UNIQUE.
const uniqueViolation = "23505"

// isUniqueViolation melaporkan apakah err berasal dari pelanggaran UNIQUE pada constraint tertentu.
// Nama constraint dicek supaya UNIQUE lain di tabel yang sama tidak salah dipetakan.
func isUniqueViolation(err error, constraint string) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == uniqueViolation && pgErr.ConstraintName == constraint
}
