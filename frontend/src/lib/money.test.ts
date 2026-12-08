import { describe, expect, it } from "vitest";

import { formatIDR } from "@/lib/money";

// Intl memisahkan "Rp" dan angka dengan spasi tak terputus (U+00A0), bukan spasi biasa.
const rp = (s: string) => `Rp\u00a0${s}`;

describe("formatIDR", () => {
  it.each([
    ["150000.50", rp("150.000,50")],
    ["150000.05", rp("150.000,05")],
    ["150000.00", rp("150.000")],
    ["0.00", rp("0")],
    ["0.05", rp("0,05")],
  ] as const)("%s → %s", (amount, want) => {
    expect(formatIDR(amount)).toBe(want);
  });

  it("saldo terbesar (MaxMoney backend) tetap eksak sampai sen", () => {
    // Lewat number (float) nilai ini menjadi ...547.760: dua digit terakhir hilang.
    expect(formatIDR("92233720368547758.07")).toBe(
      rp("92.233.720.368.547.758,07"),
    );
  });
});
