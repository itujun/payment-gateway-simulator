// Package worker berisi goroutine latar belakang yang berjalan di proses yang sama dengan HTTP
// server: scanner auto-expire invoice (T2.3), lalu pengiriman webhook (T2.7). Semuanya wajib
// terikat pada context utama supaya graceful shutdown berjalan.
package worker
