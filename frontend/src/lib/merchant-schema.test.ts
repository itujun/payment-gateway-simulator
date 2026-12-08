import { describe, expect, it } from "vitest";

import {
  callbackUrlSchema,
  invoiceSchema,
  refundSchema,
} from "@/lib/merchant-schema";

const parse = (callback_url: string) =>
  callbackUrlSchema.safeParse({ callback_url });

const FORMAT =
  "Masukkan URL lengkap, mis. https://toko.example/webhook (tanpa user:password)";

describe("callbackUrlSchema", () => {
  it.each([
    ["https://toko.example/webhook", "https://toko.example/webhook"],
    // Spasi dari salin-tempel dibuang, sama dengan TrimSpace di backend.
    ["  https://toko.example/hook  ", "https://toko.example/hook"],
    // http dan localhost lolos di sini: boleh tidaknya bergantung env server (development).
    ["http://localhost:9000/hook", "http://localhost:9000/hook"],
    ["https://[::1]:8443/x?a=1", "https://[::1]:8443/x?a=1"],
  ])("%j → %j", (input, want) => {
    const result = parse(input);
    expect(result.success && result.data.callback_url).toBe(want);
  });

  it.each([
    ["", "Callback URL wajib diisi"],
    ["   ", "Callback URL wajib diisi"],
    ["toko.example/webhook", FORMAT],
    ["ftp://toko.example/webhook", FORMAT],
    ["https://", FORMAT],
    ["https://user:pass@toko.example/webhook", FORMAT],
    ["https://user@toko.example/webhook", FORMAT],
    // Batas dalam byte seperti backend: 1100 × "é" (2 byte) = 1121 karakter tapi 2221 byte.
    [
      `https://toko.example/${"é".repeat(1100)}`,
      "Callback URL terlalu panjang (maksimal 2048 byte)",
    ],
    [
      `https://toko.example/${"a".repeat(2048)}`,
      "Callback URL terlalu panjang (maksimal 2048 byte)",
    ],
  ])("%j ditolak: %s", (input, message) => {
    const result = parse(input);
    expect(result.success).toBe(false);
    expect(result.error?.issues.map((i) => i.message)).toEqual([message]);
  });

  it("tepat 2048 byte masih diterima", () => {
    const base = "https://toko.example/";
    expect(parse(base + "a".repeat(2048 - base.length)).success).toBe(true);
  });
});

describe("invoiceSchema", () => {
  const base = {
    amount: "25.000",
    description: "",
    callback_url: "",
    expires_in: "86400",
  } as const;
  const messages = (r: { error?: { issues: { message: string }[] } }) =>
    r.error?.issues.map((i) => i.message);

  it("nominal format Indonesia, deskripsi di-trim, field opsional boleh kosong", () => {
    const r = invoiceSchema(true).safeParse({
      ...base,
      amount: "25.000,5",
      description: "  Kopi susu  ",
    });
    expect(r.success && r.data).toEqual({
      amount: "25000.50",
      description: "Kopi susu",
      callback_url: "",
      expires_in: "86400",
    });
  });

  it("tanpa callback bawaan: callback URL wajib", () => {
    expect(messages(invoiceSchema(false).safeParse(base))).toEqual([
      "Callback URL wajib diisi karena belum ada callback URL bawaan",
    ]);
    expect(
      invoiceSchema(false).safeParse({
        ...base,
        callback_url: "https://t.id/h",
      }).success,
    ).toBe(true);
  });

  it("callback URL diisi tetap dicek bentuknya walau ada bawaan", () => {
    expect(
      messages(
        invoiceSchema(true).safeParse({ ...base, callback_url: "t.id/h" }),
      ),
    ).toEqual([FORMAT]);
  });

  it("deskripsi dihitung per karakter: 255 emoji lolos, 256 ditolak", () => {
    const ok = invoiceSchema(true).safeParse({
      ...base,
      description: "☕".repeat(255),
    });
    expect(ok.success).toBe(true);
    expect(
      messages(
        invoiceSchema(true).safeParse({
          ...base,
          description: "a".repeat(256),
        }),
      ),
    ).toEqual(["Deskripsi maksimal 255 karakter"]);
  });

  it.each([
    ["", "Nominal wajib diisi"],
    ["0", "Nominal harus lebih dari nol"],
    ["25000.50", "Format nominal tidak valid, contoh: 50.000 atau 50.000,50"],
  ])("nominal %j ditolak: %s", (amount, message) => {
    expect(
      messages(invoiceSchema(true).safeParse({ ...base, amount })),
    ).toEqual([message]);
  });

  it("masa berlaku hanya dari pilihan tetap", () => {
    expect(
      invoiceSchema(true).safeParse({ ...base, expires_in: "60" }).success,
    ).toBe(false);
  });
});

describe("refundSchema", () => {
  it("alasan di-trim; kosong boleh", () => {
    expect(refundSchema.parse({ reason: "  Rusak  " })).toEqual({
      reason: "Rusak",
    });
    expect(refundSchema.parse({ reason: "   " })).toEqual({ reason: "" });
  });

  it("255 karakter lolos (dihitung per karakter), 256 ditolak", () => {
    expect(refundSchema.safeParse({ reason: "☕".repeat(255) }).success).toBe(
      true,
    );
    expect(
      refundSchema
        .safeParse({ reason: "a".repeat(256) })
        .error?.issues.map((i) => i.message),
    ).toEqual(["Alasan refund maksimal 255 karakter"]);
  });
});
