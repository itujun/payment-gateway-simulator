/**
 * Uang dari backend berupa string desimal dua angka (`"150000.50"`), sama dengan NUMERIC(19,2).
 * Diformat langsung dari string: `Intl.NumberFormat.format` membaca string angka sebagai desimal
 * eksak, jadi nilai tidak pernah lewat `number` (float) yang bisa membulatkan diam-diam.
 * Jangan `parseFloat` uang untuk dihitung.
 */
export type Money = `${number}`;

const idr = new Intl.NumberFormat("id-ID", {
  style: "currency",
  currency: "IDR",
  minimumFractionDigits: 2,
  // Rupiah utuh tanpa ",00"; ada sen tetap dua angka.
  trailingZeroDisplay: "stripIfInteger",
});

/** `"150000.50"` → `"Rp 150.000,50"`, `"150000.00"` → `"Rp 150.000"`. */
export function formatIDR(amount: Money): string {
  return idr.format(amount);
}

/** Dengan tanda arah untuk riwayat: `+Rp 50.000` (masuk) atau `Rp 50.000` dengan tanda minus matematika U+2212 (keluar). */
export function formatSignedIDR(
  amount: Money,
  direction: "credit" | "debit",
): string {
  return `${direction === "credit" ? "+" : "\u2212"}${formatIDR(amount)}`;
}
