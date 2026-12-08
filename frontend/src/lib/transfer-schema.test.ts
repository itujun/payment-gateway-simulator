import { describe, expect, it } from "vitest";

import { transferSchema } from "@/lib/transfer-schema";

const WALLET = "0193b8a0-0000-7000-8000-0000000000aa";

const parse = (to_wallet_id: string, amount: string) =>
  transferSchema.safeParse({ to_wallet_id, amount });

describe("transferSchema: nominal", () => {
  it.each([
    ["50000", "50000.00"],
    ["50.000", "50000.00"],
    ["50.000,50", "50000.50"],
    ["50000,5", "50000.50"],
    ["0,01", "0.01"],
    ["  1.000.000 ", "1000000.00"],
    // Nol di depan dibuang, nilainya tetap.
    ["0050000", "50000.00"],
  ])("%j → %j", (input, want) => {
    const result = parse(WALLET, input);
    expect(result.success && result.data.amount).toBe(want);
  });

  it.each([
    ["", "Nominal wajib diisi"],
    // Titik desimal gaya Inggris tidak boleh terbaca lima juta.
    ["50000.50", "Format nominal tidak valid, contoh: 50.000 atau 50.000,50"],
    ["50.00", "Format nominal tidak valid, contoh: 50.000 atau 50.000,50"],
    ["50000,505", "Format nominal tidak valid, contoh: 50.000 atau 50.000,50"],
    ["Rp50.000", "Format nominal tidak valid, contoh: 50.000 atau 50.000,50"],
    ["-50000", "Format nominal tidak valid, contoh: 50.000 atau 50.000,50"],
    ["0", "Nominal harus lebih dari nol"],
    ["0,00", "Nominal harus lebih dari nol"],
  ])("%j ditolak: %s", (input, message) => {
    const result = parse(WALLET, input);
    expect(result.success).toBe(false);
    expect(result.error?.issues.map((i) => i.message)).toEqual([message]);
  });
});

describe("transferSchema: wallet tujuan", () => {
  it("spasi dibuang dan huruf dikecilkan", () => {
    const result = parse(`  ${WALLET.toUpperCase()}\n`, "1");
    expect(result.success && result.data.to_wallet_id).toBe(WALLET);
  });

  it.each([
    ["", "Nomor wallet tujuan wajib diisi"],
    [
      "budi@example.com",
      "Nomor wallet tidak valid. Salin dari dashboard penerima.",
    ],
    [
      WALLET.slice(0, -1),
      "Nomor wallet tidak valid. Salin dari dashboard penerima.",
    ],
  ])("%j ditolak: %s", (input, message) => {
    const result = parse(input, "1");
    expect(result.success).toBe(false);
    expect(result.error?.issues.map((i) => i.message)).toEqual([message]);
  });
});
