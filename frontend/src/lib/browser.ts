/**
 * Pindah ke halaman di luar aplikasi (halaman pembayaran Midtrans). Hanya HTTPS: URL dari server
 * yang rusak atau dipalsukan tidak boleh membuka `javascript:` atau `http:` biasa.
 * Dipisah ke file sendiri supaya test bisa menggantinya (jsdom tidak bisa benar-benar pindah halaman).
 */
export function redirectTo(url: string): void {
  const target = new URL(url);
  if (target.protocol !== "https:") {
    throw new Error(`redirect ditolak: skema ${target.protocol}`);
  }
  window.location.assign(target.href);
}
