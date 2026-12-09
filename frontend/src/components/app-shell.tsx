import { useState } from "react";
import type { ReactNode } from "react";
import { Link, NavLink } from "react-router";

import { Button } from "@/components/ui/button";
import { isApiError } from "@/lib/api-error";
import { homePath, roleLabel } from "@/lib/roles";
import { logOut } from "@/lib/session";
import type { Role, Session } from "@/lib/session";

// Menu tiap role. Halaman baru (top-up, transfer, invoice, ...) ditambahkan di sini.
const navItems: Record<Role, { to: string; label: string }[]> = {
  user: [
    { to: "/user", label: "Dashboard" },
    { to: "/user/topup", label: "Top-up" },
    { to: "/user/transfer", label: "Transfer" },
  ],
  merchant: [
    { to: "/merchant", label: "Dashboard" },
    { to: "/merchant/payments/new", label: "Buat invoice" },
  ],
  admin: [
    { to: "/admin", label: "Akun" },
    { to: "/admin/transactions", label: "Transaksi" },
    { to: "/admin/webhooks", label: "Webhook" },
  ],
};

export function AppShell({
  session,
  children,
}: {
  session: Session;
  children: ReactNode;
}) {
  const { role, email } = session.user;
  const [leaving, setLeaving] = useState(false);
  const [error, setError] = useState<string | null>(null);

  async function handleLogout() {
    setLeaving(true);
    setError(null);
    try {
      // Berhasil: sesi kosong, lalu RequireRole sendiri yang mengarahkan ke /login.
      await logOut();
    } catch (err) {
      setError(
        isApiError(err)
          ? err.message
          : "Gagal keluar. Coba lagi sebentar lagi.",
      );
      setLeaving(false);
    }
  }

  return (
    <div className="min-h-svh">
      <header className="border-b">
        <div className="mx-auto flex max-w-5xl flex-wrap items-center gap-x-6 gap-y-2 px-4 py-3">
          <Link to={homePath[role]} className="font-semibold tracking-tight">
            PayWaySim
          </Link>
          <nav aria-label="Menu utama" className="flex flex-wrap gap-1">
            {navItems[role].map((item) => (
              <NavLink
                key={item.to}
                to={item.to}
                end
                className="rounded-md px-2 py-1 text-sm text-muted-foreground hover:text-foreground aria-[current=page]:bg-muted aria-[current=page]:text-foreground"
              >
                {item.label}
              </NavLink>
            ))}
          </nav>
          <div className="ml-auto flex items-center gap-3 text-sm">
            <span className="text-muted-foreground">{email}</span>
            <span className="rounded-md border px-2 py-0.5 text-xs font-medium">
              {roleLabel[role]}
            </span>
            <Button
              variant="outline"
              size="sm"
              onClick={handleLogout}
              disabled={leaving}
            >
              {leaving ? "Keluar..." : "Keluar"}
            </Button>
          </div>
        </div>
      </header>
      {error !== null && (
        <p
          role="alert"
          className="mx-auto mt-4 max-w-5xl px-4 text-sm text-destructive"
        >
          {error}
        </p>
      )}
      <main className="mx-auto max-w-5xl px-4 py-8">{children}</main>
    </div>
  );
}
