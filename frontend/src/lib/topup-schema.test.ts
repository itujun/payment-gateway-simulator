import { describe, expect, it } from "vitest";

import { topupSchema } from "@/lib/topup-schema";

const parse = (amount: string) => topupSchema.safeParse({ amount });

describe("topupSchema", () => {
  it.each([
    ["50000", "50000"],
    ["50.000", "50000"],
    ["  10.000.000 ", "10000000"],
    ["10000", "10000"],
    // Nol di depan dibuang, nilainya tetap.
    ["0050000", "50000"],
  ])("%j → %j", (input, want) => {
    const result = parse(input);
    expect(result.success && result.data.amount).toBe(want);
  });

  it.each([
    ["", "Nominal wajib diisi"],
    ["50000,50", "Top-up harus rupiah utuh, tanpa sen"],
    // Titik desimal gaya Inggris tidak boleh terbaca lima juta.
    ["50000.50", "Format nominal tidak valid, contoh: 50000 atau 50.000"],
    ["50.00", "Format nominal tidak valid, contoh: 50000 atau 50.000"],
    ["Rp50.000", "Format nominal tidak valid, contoh: 50000 atau 50.000"],
    ["-50000", "Format nominal tidak valid, contoh: 50000 atau 50.000"],
    ["9999", "Nominal minimal Rp 10.000 dan maksimal Rp 10.000.000"],
    ["10000001", "Nominal minimal Rp 10.000 dan maksimal Rp 10.000.000"],
    // Sangat panjang: Number(...) = Infinity, tetap di atas batas.
    ["9".repeat(400), "Nominal minimal Rp 10.000 dan maksimal Rp 10.000.000"],
  ])("%j ditolak: %s", (input, message) => {
    const result = parse(input);
    expect(result.success).toBe(false);
    expect(result.error?.issues.map((i) => i.message)).toEqual([message]);
  });
});
