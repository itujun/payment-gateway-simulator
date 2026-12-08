import { describe, expect, it } from "vitest";

import { callbackUrlSchema } from "@/lib/merchant-schema";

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
