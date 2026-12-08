// Bentuk UUID (8-4-4-4-12 heksadesimal), versi apa pun. Hanya untuk menolak tautan rusak
// sebelum memanggil server; server tetap yang memutuskan ID itu ada atau tidak.
const UUID_PATTERN =
  /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

export function isUuid(value: string): boolean {
  return UUID_PATTERN.test(value);
}
