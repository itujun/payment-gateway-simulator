import { z } from "zod";

import type { Money } from "@/lib/money";

// Cermin `parseTopupAmount` di backend (usecase/wallet/topup.go): rupiah utuh, Rp10.000 sampai
// Rp10.000.000. Berlaku untuk Midtrans dan simulasi. Backend tetap penentu akhir; aturan di sini
// hanya supaya user langsung tahu tanpa menunggu server.
export const MIN_TOPUP_RUPIAH = 10_000;
export const MAX_TOPUP_RUPIAH = 10_000_000;

/** Pilihan cepat di form top-up. */
export const TOPUP_PRESETS = [50_000, 100_000, 250_000, 500_000] as const;

/**
 * Nominal yang diketik user: `50000` atau dengan titik ribuan `50.000`. Titik di posisi lain
 * ditolak, bukan diabaikan: `50000.50` (gaya desimal Inggris) tidak boleh terbaca lima juta.
 * Hasilnya string angka untuk backend (`"50000"`), tanpa pernah lewat `number` untuk nilai uang.
 */
export const topupAmountSchema = z
  .string()
  .trim()
  .min(1, { message: "Nominal wajib diisi", abort: true })
  .refine((s) => !s.includes(","), {
    message: "Top-up harus rupiah utuh, tanpa sen",
    abort: true,
  })
  .refine((s) => /^\d+$/.test(s) || /^\d{1,3}(\.\d{3})+$/.test(s), {
    message: "Format nominal tidak valid, contoh: 50000 atau 50.000",
    abort: true,
  })
  .transform((s) => s.replaceAll(".", "").replace(/^0+(?=\d)/, ""))
  // `Number` di sini hanya untuk membandingkan batas, bukan untuk nilai yang dikirim. Angka yang
  // sangat panjang menjadi besar sekali (atau Infinity), jadi tetap ditolak sebagai di atas batas.
  .refine(
    (s) => Number(s) >= MIN_TOPUP_RUPIAH && Number(s) <= MAX_TOPUP_RUPIAH,
    "Nominal minimal Rp 10.000 dan maksimal Rp 10.000.000",
  )
  .transform((s) => s as Money);

export const topupSchema = z.object({ amount: topupAmountSchema });

export type TopupInput = z.input<typeof topupSchema>;
export type TopupValues = z.output<typeof topupSchema>;
