package domain

import "errors"

// ErrEmailAlreadyExists berarti email sudah dipakai akun lain.
var ErrEmailAlreadyExists = errors.New("email already exists")

// ErrUserNotFound berarti tidak ada akun dengan kunci pencarian tersebut.
var ErrUserNotFound = errors.New("user not found")

// ErrUserInactive berarti akun sudah dinonaktifkan.
var ErrUserInactive = errors.New("user inactive")

// ErrWalletNotFound berarti tidak ada wallet milik akun tersebut.
var ErrWalletNotFound = errors.New("wallet not found")

// ErrRefreshTokenNotFound berarti refresh token tidak dikenal atau sudah kedaluwarsa.
var ErrRefreshTokenNotFound = errors.New("refresh token not found")

// ErrRefreshTokenReused berarti refresh token yang sudah dicabut dipakai lagi.
// Pemilik asli tidak pernah melakukan ini, jadi token itu kemungkinan besar dicuri.
var ErrRefreshTokenReused = errors.New("refresh token reused")
