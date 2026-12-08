import type { Role } from "@/lib/session";

/** Halaman awal tiap role. */
export const homePath: Record<Role, string> = {
  user: "/user",
  merchant: "/merchant",
  admin: "/admin",
};

/**
 * Awalan path semua halaman tiap role. `/pay` milik user: alamatnya ditentukan backend
 * (`checkout_url` = `PUBLIC_APP_URL/pay/{id}`) dan dibagikan merchant ke pembayar, jadi tidak
 * bisa berada di bawah `/user`.
 */
const areas: Record<Role, readonly string[]> = {
  user: [homePath.user, "/pay"],
  merchant: [homePath.merchant],
  admin: [homePath.admin],
};

export const roleLabel: Record<Role, string> = {
  user: "User",
  merchant: "Merchant",
  admin: "Admin",
};

/**
 * `true` bila `path` berada di salah satu area role ini. Dipakai setelah login: halaman asal
 * milik role lain (mis. merchant login di browser yang tadi membuka halaman admin) diabaikan.
 * Karena harus diawali awalan area, nilai seperti `//situs-lain.com` juga tidak pernah lolos.
 */
export function belongsTo(role: Role, path: string): boolean {
  return areas[role].some(
    (area) =>
      path === area ||
      path.startsWith(`${area}/`) ||
      path.startsWith(`${area}?`),
  );
}
