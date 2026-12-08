// Backend menyimpan dan mengirim waktu dalam UTC; frontend yang mengubahnya ke WIB (Keputusan
// T0.5). Zona sengaja ditulis tetap, bukan zona browser: semua user melihat jam yang sama, dan
// test tidak bergantung pada zona mesin. WIB tidak punya daylight saving, jadi offset selalu +07:00.
const TIME_ZONE = "Asia/Jakarta";
const WIB_OFFSET = "+07:00";

const dateTime = new Intl.DateTimeFormat("id-ID", {
  timeZone: TIME_ZONE,
  dateStyle: "medium",
  timeStyle: "short",
});

/** `"2026-12-01T03:15:00Z"` → `"1 Des 2026, 10.15 WIB"`. */
export function formatDateTime(iso: string): string {
  return `${dateTime.format(new Date(iso))} WIB`;
}

/** `true` bila `value` tanggal kalender yang ada, format `YYYY-MM-DD` (nilai `<input type="date">`). */
export function isValidDay(value: string): boolean {
  const m = /^(\d{4})-(\d{2})-(\d{2})$/.exec(value);
  if (!m) return false;
  const [y, mo, d] = [Number(m[1]), Number(m[2]), Number(m[3])];
  // Date.UTC menggeser tanggal yang tidak ada (31 Februari → 3 Maret); cek bahwa tidak bergeser.
  const date = new Date(Date.UTC(y, mo - 1, d));
  return (
    date.getUTCFullYear() === y &&
    date.getUTCMonth() === mo - 1 &&
    date.getUTCDate() === d
  );
}

/** `YYYY-MM-DD` hari berikutnya. Dihitung di UTC supaya tidak terpengaruh zona mesin. */
function nextDay(day: string): string {
  const date = new Date(`${day}T00:00:00Z`);
  date.setUTCDate(date.getUTCDate() + 1);
  return date.toISOString().slice(0, 10);
}

/** `true` bila tanggal awal jatuh setelah tanggal akhir (keduanya terisi). */
export function isInvalidRange(fromDay: string, toDay: string): boolean {
  // Format YYYY-MM-DD bisa dibandingkan sebagai teks: urutan teks = urutan tanggal.
  return fromDay !== "" && toDay !== "" && fromDay > toDay;
}

/**
 * Rentang hari WIB untuk filter riwayat. Backend memakai rentang setengah terbuka `[from, to)`:
 * `from` = 00:00 WIB hari pertama (ikut), `to` = 00:00 WIB hari SETELAH hari terakhir (tidak ikut),
 * jadi seluruh hari terakhir tetap masuk. Hari kosong atau tidak valid diabaikan.
 */
export function wibDayRange(
  fromDay: string,
  toDay: string,
): { from?: string; to?: string } {
  return {
    ...(isValidDay(fromDay) && { from: `${fromDay}T00:00:00${WIB_OFFSET}` }),
    ...(isValidDay(toDay) && { to: `${nextDay(toDay)}T00:00:00${WIB_OFFSET}` }),
  };
}
