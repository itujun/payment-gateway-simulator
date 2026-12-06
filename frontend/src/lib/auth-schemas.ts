import { z } from "zod";

// Cermin aturan backend `internal/usecase/auth/service.go` (validateAccount, validBusinessName).
// Ubah keduanya bersamaan. Backend tetap penentu akhir: Zod hanya supaya user tahu lebih cepat.
export const MAX_EMAIL_LEN = 254;
export const MIN_PASSWORD_LEN = 8;
export const MAX_PASSWORD_LEN = 128;
export const MIN_BUSINESS_NAME_LEN = 2;
export const MAX_BUSINESS_NAME_LEN = 100;

/**
 * Jumlah karakter seperti `utf8.RuneCountInString` di Go. `str.length` menghitung unit UTF-16,
 * jadi emoji 😀 terhitung 2 padahal backend menghitung 1.
 */
export const runeCount = (s: string) => [...s].length;

/** Dinormalisasi seperti `domain.NormalizeEmail` (trim + huruf kecil) sebelum diperiksa. */
const emailSchema = z
  .string()
  .trim()
  .toLowerCase()
  .min(1, "Email wajib diisi")
  // Backend menghitung byte (`len`), di sini unit UTF-16. Sama saja, karena z.email hanya
  // menerima ASCII (1 karakter = 1 byte); email non-ASCII sudah ditolak sebagai format salah.
  .max(MAX_EMAIL_LEN, "Email terlalu panjang")
  .pipe(z.email("Format email tidak valid"));

/** Password baru: 8–128 karakter, minimal satu huruf dan satu angka (`unicode.IsLetter`/`IsDigit`). */
const newPasswordSchema = z
  .string()
  .min(1, { error: "Password wajib diisi", abort: true })
  .refine(
    (s) => runeCount(s) >= MIN_PASSWORD_LEN && runeCount(s) <= MAX_PASSWORD_LEN,
    `Password harus ${MIN_PASSWORD_LEN}–${MAX_PASSWORD_LEN} karakter`,
  )
  .refine(
    (s) => /\p{L}/u.test(s) && /\p{Nd}/u.test(s),
    "Password harus berisi huruf dan angka",
  );

export const loginSchema = z.object({
  email: emailSchema,
  // Login tidak memeriksa aturan password baru: aturan bisa berubah tanpa mengunci akun lama
  // (sama dengan backend). Cukup wajib diisi.
  password: z.string().min(1, "Password wajib diisi"),
});

const accountFields = {
  email: emailSchema,
  password: newPasswordSchema,
  confirmPassword: z.string(),
};

// Konfirmasi hanya ada di frontend (tidak dikirim ke backend), supaya salah ketik ketahuan.
const passwordsMatch = (v: { password: string; confirmPassword: string }) =>
  v.password === v.confirmPassword;
const passwordsMismatch = {
  error: "Konfirmasi password tidak sama",
  path: ["confirmPassword"],
};

export const registerUserSchema = z
  .object(accountFields)
  .refine(passwordsMatch, passwordsMismatch);

export const registerMerchantSchema = z
  .object({
    ...accountFields,
    businessName: z
      .string()
      .trim()
      .min(1, { error: "Nama bisnis wajib diisi", abort: true })
      .refine(
        (s) =>
          runeCount(s) >= MIN_BUSINESS_NAME_LEN &&
          runeCount(s) <= MAX_BUSINESS_NAME_LEN,
        `Nama bisnis harus ${MIN_BUSINESS_NAME_LEN}–${MAX_BUSINESS_NAME_LEN} karakter`,
      )
      // `unicode.IsControl` di Go = kategori Cc (mis. enter, tab).
      .refine(
        (s) => !/\p{Cc}/u.test(s),
        "Nama bisnis tidak boleh berisi enter atau tab",
      ),
  })
  .refine(passwordsMatch, passwordsMismatch);

export type LoginValues = z.output<typeof loginSchema>;
export type RegisterUserValues = z.output<typeof registerUserSchema>;
export type RegisterMerchantValues = z.output<typeof registerMerchantSchema>;
