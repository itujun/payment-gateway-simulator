import { z } from "zod";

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

/**
 * Callback URL default merchant. Hanya bentuknya yang dicek di sini. Wajib https (production) dan
 * larangan localhost/IP privat bergantung pada env server, jadi diputuskan backend
 * (`VALIDATION_ERROR`, pesannya ditampilkan di bawah field).
 */
export const callbackUrlSchema = z.object({
  callback_url: z
    .string()
    .trim()
    .min(1, { message: "Callback URL wajib diisi", abort: true })
    .refine((s) => bytes(s) <= CALLBACK_URL_MAX_BYTES, {
      message: `Callback URL terlalu panjang (maksimal ${CALLBACK_URL_MAX_BYTES} byte)`,
      abort: true,
    })
    .refine(isWebURL, {
      message:
        "Masukkan URL lengkap, mis. https://toko.example/webhook (tanpa user:password)",
    }),
});

export type CallbackUrlValues = z.output<typeof callbackUrlSchema>;
