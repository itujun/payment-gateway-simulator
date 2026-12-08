import { z } from "zod";

import type { Money } from "@/lib/money";
import { isUuid } from "@/lib/uuid";

/**
 * Wallet ID penerima (nomor wallet yang dibagikan penerima sendiri). Spasi dari salin-tempel
 * dibuang dan huruf dikecilkan, supaya sama persis dengan `GET /wallet` saat dibandingkan dengan
 * wallet sendiri. Hanya bentuknya yang dicek di sini; ada atau tidaknya wallet diputuskan server.
 */
export const recipientSchema = z
  .string()
  .trim()
  .min(1, { message: "Nomor wallet tujuan wajib diisi", abort: true })
  .refine(isUuid, {
    message: "Nomor wallet tidak valid. Salin dari dashboard penerima.",
    abort: true,
  })
  .transform((s) => s.toLowerCase());

// Ribuan bertitik + koma desimal (gaya Indonesia), atau angka polos dengan koma desimal.
const GROUPED = /^\d{1,3}(\.\d{3})+(,\d{1,2})?$/;
const PLAIN = /^\d+(,\d{1,2})?$/;

/**
 * Nominal transfer cara rupiah ditulis: `50000`, `50.000`, `50.000,50`, `50000,5`. Hasilnya
 * string desimal untuk backend (`"50000.50"`), tidak pernah lewat `number`. Titik di posisi
 * selain ribuan ditolak: `50000.50` (gaya Inggris) tidak boleh terbaca lima juta.
 * Cermin `ParseMoney` + `ErrInvalidAmount` di backend: maks. dua angka sen, lebih dari nol.
 * Saldo cukup atau tidak tetap diputuskan server (`INSUFFICIENT_BALANCE`), tidak dihitung di sini.
 */
export const transferAmountSchema = z
  .string()
  .trim()
  .min(1, { message: "Nominal wajib diisi", abort: true })
  .refine((s) => GROUPED.test(s) || PLAIN.test(s), {
    message: "Format nominal tidak valid, contoh: 50.000 atau 50.000,50",
    abort: true,
  })
  .transform((s) => {
    const [rupiah = "", sen = ""] = s.replaceAll(".", "").split(",");
    return `${rupiah.replace(/^0+(?=\d)/, "")}.${sen.padEnd(2, "0")}` as Money;
  })
  .refine((s) => /[1-9]/.test(s), "Nominal harus lebih dari nol");

export const transferSchema = z.object({
  to_wallet_id: recipientSchema,
  amount: transferAmountSchema,
});

export type TransferInput = z.input<typeof transferSchema>;
/** Bentuk yang dikirim ke `POST /wallet/transfer` dan dipakai sebagai isi Idempotency-Key. */
export type TransferValues = z.output<typeof transferSchema>;
