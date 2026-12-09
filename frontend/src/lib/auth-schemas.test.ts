import { describe, expect, it } from "vitest";
import type { z } from "zod";

import {
  loginSchema,
  registerMerchantSchema,
  registerUserSchema,
  runeCount,
} from "@/lib/auth-schemas";

/** Pesan error pertama per field (path digabung titik), seperti yang tampil di form. */
function errorsOf(schema: z.ZodType, input: unknown): Record<string, string> {
  const result = schema.safeParse(input);
  if (result.success) return {};
  const out: Record<string, string> = {};
  for (const issue of result.error.issues) {
    out[issue.path.join(".")] ??= issue.message;
  }
  return out;
}

const goodUser = {
  email: "budi@example.com",
  password: "rahasia123",
  confirmPassword: "rahasia123",
};

describe("runeCount", () => {
  it("menghitung karakter seperti utf8.RuneCountInString, bukan unit UTF-16", () => {
    expect(runeCount("abc")).toBe(3);
    expect(runeCount("é")).toBe(1);
    expect("😀".length).toBe(2);
    expect(runeCount("😀")).toBe(1);
  });
});

describe("loginSchema", () => {
  it("merapikan email seperti domain.NormalizeEmail", () => {
    const parsed = loginSchema.parse({
      email: "  Budi@Example.COM ",
      password: "x",
    });
    expect(parsed.email).toBe("budi@example.com");
  });

  it("password lama apa pun diterima, asal diisi", () => {
    expect(
      loginSchema.safeParse({ email: "a@b.id", password: "x" }).success,
    ).toBe(true);
  });

  it.each([
    [{ email: "", password: "" }, "email", "Email wajib diisi"],
    [{ email: "   ", password: "x" }, "email", "Email wajib diisi"],
    [{ email: "budi", password: "x" }, "email", "Format email tidak valid"],
    [{ email: "a@b.id", password: "" }, "password", "Password wajib diisi"],
  ])("%j → %s: %s", (input, field, message) => {
    expect(errorsOf(loginSchema, input)[field]).toBe(message);
  });

  it.each(["admin@localhost", "admin@paywaysim", "a@x_y.id"])(
    "email yang diterima backend (net/mail) tetap bisa login: %s",
    (email) => {
      expect(errorsOf(loginSchema, { email, password: "x" }).email).toBe(
        undefined,
      );
    },
  );

  it.each(["@x.id", "budi@", "budi x"])(
    "tanpa @ berisi di kedua sisi ditolak tanpa request: %j",
    (email) => {
      expect(errorsOf(loginSchema, { email, password: "x" }).email).toBe(
        "Format email tidak valid",
      );
    },
  );

  it("email maksimal 254 karakter: 254 diterima, 255 ditolak", () => {
    const local = "a".repeat(64);
    // 64 + "@" + 63 + "." + 63 + "." + 58 + ".id" = 254 karakter.
    const domain = `${"b".repeat(63)}.${"c".repeat(63)}.${"d".repeat(58)}.id`;
    const email = `${local}@${domain}`;
    expect(email.length).toBe(254);
    expect(errorsOf(loginSchema, { email, password: "x" }).email).toBe(
      undefined,
    );
    expect(
      errorsOf(loginSchema, { email: `${email}x`, password: "x" }).email,
    ).toBe("Email terlalu panjang");
  });
});

describe("registerUserSchema", () => {
  it("register sengaja lebih ketat dari login: domain tanpa titik ditolak", () => {
    expect(
      errorsOf(registerUserSchema, { ...goodUser, email: "admin@localhost" })
        .email,
    ).toBe("Format email tidak valid");
  });

  it("menerima akun yang sah", () => {
    expect(errorsOf(registerUserSchema, goodUser)).toEqual({});
  });

  it.each([
    ["1234567", "Password harus 8–128 karakter"],
    ["a1".repeat(64) + "b", "Password harus 8–128 karakter"],
    ["rahasiaaja", "Password harus berisi huruf dan angka"],
    ["12345678", "Password harus berisi huruf dan angka"],
    ["", "Password wajib diisi"],
  ])("password %j → %s", (password, message) => {
    expect(
      errorsOf(registerUserSchema, {
        ...goodUser,
        password,
        confirmPassword: password,
      }).password,
    ).toBe(message);
  });

  it("batas password dihitung per karakter: 128 é1 diterima, 129 ditolak", () => {
    const ok = "é".repeat(127) + "1";
    expect(
      errorsOf(registerUserSchema, {
        ...goodUser,
        password: ok,
        confirmPassword: ok,
      }),
    ).toEqual({});
    const tooLong = ok + "x";
    expect(
      errorsOf(registerUserSchema, {
        ...goodUser,
        password: tooLong,
        confirmPassword: tooLong,
      }).password,
    ).toBe("Password harus 8–128 karakter");
  });

  it("huruf dan angka non-ASCII dihitung, seperti unicode.IsLetter/IsDigit", () => {
    // "١" = angka Arab-Indic (kategori Nd), "ñ" = huruf.
    const password = "ññññññññ١";
    expect(
      errorsOf(registerUserSchema, {
        ...goodUser,
        password,
        confirmPassword: password,
      }),
    ).toEqual({});
  });

  it("konfirmasi yang beda ditempel ke confirmPassword", () => {
    expect(
      errorsOf(registerUserSchema, {
        ...goodUser,
        confirmPassword: "rahasia124",
      }),
    ).toEqual({ confirmPassword: "Konfirmasi password tidak sama" });
  });
});

describe("registerMerchantSchema", () => {
  const goodMerchant = { ...goodUser, businessName: "TokoKopi" };

  it("nama bisnis di-trim", () => {
    const parsed = registerMerchantSchema.parse({
      ...goodMerchant,
      businessName: "  TokoKopi  ",
    });
    expect(parsed.businessName).toBe("TokoKopi");
  });

  it.each([
    ["", "Nama bisnis wajib diisi"],
    ["  ", "Nama bisnis wajib diisi"],
    ["A", "Nama bisnis harus 2–100 karakter"],
    ["é".repeat(101), "Nama bisnis harus 2–100 karakter"],
    ["Toko\nKopi", "Nama bisnis tidak boleh berisi enter atau tab"],
    ["Toko\tKopi", "Nama bisnis tidak boleh berisi enter atau tab"],
  ])("nama %j → %s", (businessName, message) => {
    expect(
      errorsOf(registerMerchantSchema, { ...goodMerchant, businessName })
        .businessName,
    ).toBe(message);
  });

  it("nama 100 karakter non-ASCII diterima", () => {
    expect(
      errorsOf(registerMerchantSchema, {
        ...goodMerchant,
        businessName: "é".repeat(100),
      }),
    ).toEqual({});
  });
});
