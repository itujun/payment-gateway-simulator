// Package worker berisi goroutine latar belakang: pengiriman webhook dan scanner.
// Semuanya wajib terikat pada context utama supaya graceful shutdown berjalan.
package worker
