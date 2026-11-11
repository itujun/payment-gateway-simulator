package domain

import "errors"

// ErrEmailAlreadyExists berarti email sudah dipakai akun lain.
var ErrEmailAlreadyExists = errors.New("email already exists")
