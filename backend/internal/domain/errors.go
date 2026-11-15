package domain

import "errors"

// ErrEmailAlreadyExists berarti email sudah dipakai akun lain.
var ErrEmailAlreadyExists = errors.New("email already exists")

// ErrUserNotFound berarti tidak ada akun dengan kunci pencarian tersebut.
var ErrUserNotFound = errors.New("user not found")
