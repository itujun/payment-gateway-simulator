import type { Role } from "@/lib/session";

/** Halaman awal tiap role. Semua halaman sebuah role berada di bawah path ini. */
export const homePath: Record<Role, string> = {
  user: "/user",
  merchant: "/merchant",
  admin: "/admin",
};

export const roleLabel: Record<Role, string> = {
  user: "User",
  merchant: "Merchant",
  admin: "Admin",
};

/**
 * `true` bila `path` berada di area role ini. Dipakai setelah login: halaman asal milik
 * role lain (mis. merchant login di browser yang tadi membuka halaman admin) diabaikan.
 * Karena harus diawali path role, nilai seperti `//situs-lain.com` juga tidak pernah lolos.
 */
export function belongsTo(role: Role, path: string): boolean {
  const home = homePath[role];
  return (
    path === home || path.startsWith(`${home}/`) || path.startsWith(`${home}?`)
  );
}
