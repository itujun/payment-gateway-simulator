import { z } from "zod";

import { transferAmountSchema } from "@/lib/transfer-schema";

/** Batas backend (`callbackurl.MaxLength`, dalam byte). */
export const CALLBACK_URL_MAX_BYTES = 2048;

const bytes = (s: string) => new TextEncoder().encode(s).length;

/** URL http/https lengkap dengan host, tanpa `user:password` (cermin `callbackurl.Validate`). */
function isWebURL(s: string): boolean {
  const u = URL.parse(s);
  return (
    u !== null &&
    (u.protocol === "https:" || u.protocol === "http:") &&
    u.hostname !== "" &&
    u.username === "" &&
    u.password === ""
  );
}

/** Aturan bentuk callback URL; teks kosong dibiarkan lolos (wajib atau tidaknya diatur pemakai). */
function callbackURLRules(schema: z.ZodString) {
  return schema
    .refine((s) => s === "" || bytes(s) <= CALLBACK_URL_MAX_BYTES, {
      message: `Callback URL terlalu panjang (maksimal ${CALLBACK_URL_MAX_BYTES} byte)`,
      abort: true,
    })
    .refine((s) => s === "" || isWebURL(s), {
      message:
        "Masukkan URL lengkap, mis. https://toko.example/webhook (tanpa user:password)",
    });
}

/**
 * Callback URL default merchant. Hanya bentuknya yang dicek di sini. Wajib https (production) dan
 * larangan localhost/IP privat bergantung pada env server, jadi diputuskan backend
 * (`VALIDATION_ERROR`, pesannya ditampilkan di bawah field).
 */
export const callbackUrlSchema = z.object({
  callback_url: callbackURLRules(
    z
      .string()
      .trim()
      .min(1, { message: "Callback URL wajib diisi", abort: true }),
  ),
});

export type CallbackUrlValues = z.output<typeof callbackUrlSchema>;

/**
 * Teks opsional yang di-trim dengan batas karakter. Dihitung per karakter seperti
 * `utf8.RuneCountInString` di backend, bukan per unit UTF-16 (`"☕".length` = 1, emoji wajah = 2).
 */
function optionalText(max: number, label: string) {
  return z
    .string()
    .trim()
    .refine((s) => [...s].length <= max, {
      message: `${label} maksimal ${max} karakter`,
    });
}

/** Batas backend (`payment.MaxDescriptionLength`, dalam karakter). */
export const DESCRIPTION_MAX_CHARS = 255;

/** Pilihan masa berlaku invoice, dalam detik (backend menerima 300–604800). */
export const EXPIRY_PRESETS = [
  { value: "900", label: "15 menit" },
  { value: "3600", label: "1 jam" },
  { value: "86400", label: "24 jam" },
  { value: "604800", label: "7 hari" },
] as const;

/** Sama dengan bawaan backend bila `expires_in` tidak dikirim. */
export const DEFAULT_EXPIRY = "86400";

type ExpiryValue = (typeof EXPIRY_PRESETS)[number]["value"];
const expiryValues = EXPIRY_PRESETS.map((p) => p.value) as [
  ExpiryValue,
  ...ExpiryValue[],
];

/**
 * Form buat invoice. `hasDefaultCallback` dari profil merchant: tanpa callback URL bawaan, field
 * callback wajib diisi (backend menolak dengan `CALLBACK_URL_REQUIRED`). Nominal memakai format
 * yang sama dengan transfer: `25.000` atau `25.000,50`, lebih dari nol, maks. dua angka sen.
 */
export function invoiceSchema(hasDefaultCallback: boolean) {
  const callback = z.string().trim();
  return z.object({
    amount: transferAmountSchema,
    description: optionalText(DESCRIPTION_MAX_CHARS, "Deskripsi"),
    callback_url: callbackURLRules(
      hasDefaultCallback
        ? callback
        : callback.min(1, {
            message:
              "Callback URL wajib diisi karena belum ada callback URL bawaan",
            abort: true,
          }),
    ),
    // Tetap teks di form (nilai ToggleGroup); diubah ke angka saat body dibuat (`createPayment`).
    expires_in: z.enum(expiryValues),
  });
}

export type InvoiceInput = z.input<ReturnType<typeof invoiceSchema>>;
export type InvoiceValues = z.output<ReturnType<typeof invoiceSchema>>;

/** Batas backend (`refund.MaxReasonLength`, dalam karakter). */
export const REFUND_REASON_MAX_CHARS = 255;

/** Alasan refund; kosong berarti tanpa alasan (backend menyimpan NULL). */
export const refundSchema = z.object({
  reason: optionalText(REFUND_REASON_MAX_CHARS, "Alasan refund"),
});

export type RefundValues = z.output<typeof refundSchema>;
