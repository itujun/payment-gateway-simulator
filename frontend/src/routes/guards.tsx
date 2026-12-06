import { useEffect, useState } from "react";
import { Navigate, Outlet, useLocation } from "react-router";

import { AppShell } from "@/components/app-shell";
import {
  ForbiddenPage,
  RestoreFailedScreen,
  RestoringScreen,
} from "@/components/status-screens";
import { useSession } from "@/hooks/use-session";
import { isApiError } from "@/lib/api-error";
import { belongsTo, homePath } from "@/lib/roles";
import { getSession, refreshSession } from "@/lib/session";
import type { Role } from "@/lib/session";

// Guard di sisi frontend hanya untuk pengalaman pengguna (menu dan halaman yang tepat).
// Hak akses sebenarnya tetap ditegakkan backend lewat Auth + RequireRole.

type RestoreStatus = "pending" | "done" | "failed";

/**
 * Root semua route. Sesi hanya ada di memori, jadi setelah halaman dimuat ulang sesi
 * dipulihkan dulu lewat refresh (cookie) sebelum guard lain memutuskan apa pun.
 *   - refresh berhasil → login;
 *   - 401/403 (tidak ada cookie, kedaluwarsa, akun nonaktif) → belum login;
 *   - gagal sementara (jaringan, 429, 5xx) → layar "Coba lagi", BUKAN ke login,
 *     karena cookie mungkin masih sah.
 */
export function SessionRestore() {
  const [status, setStatus] = useState<RestoreStatus>(() =>
    getSession() === null ? "pending" : "done",
  );

  useEffect(() => {
    if (status !== "pending") return;
    // StrictMode menjalankan effect dua kali di dev; keduanya berbagi satu refresh
    // (single-flight), dan hanya effect yang masih aktif yang boleh mengubah state.
    let active = true;
    refreshSession().then(
      () => {
        if (active) setStatus("done");
      },
      (err: unknown) => {
        if (!active) return;
        const noSession =
          isApiError(err) && (err.status === 401 || err.status === 403);
        setStatus(noSession ? "done" : "failed");
      },
    );
    return () => {
      active = false;
    };
  }, [status]);

  if (status === "pending") return <RestoringScreen />;
  if (status === "failed") {
    return <RestoreFailedScreen onRetry={() => setStatus("pending")} />;
  }
  return <Outlet />;
}

/**
 * Area satu role, dibungkus layout. Belum login → /login dengan alamat asal disimpan.
 * Login dengan role lain → "Akses ditolak" (bukan dialihkan diam-diam), dengan tautan
 * ke dashboard sendiri.
 */
export function RequireRole({ role }: { role: Role }) {
  const session = useSession();
  const location = useLocation();

  if (session === null) {
    return (
      <Navigate
        to="/login"
        replace
        state={{ from: location.pathname + location.search }}
      />
    );
  }
  if (session.user.role !== role) {
    return (
      <AppShell session={session}>
        <ForbiddenPage home={homePath[session.user.role]} />
      </AppShell>
    );
  }
  return (
    <AppShell session={session}>
      <Outlet />
    </AppShell>
  );
}

/**
 * Halaman untuk tamu (login, nanti register). Sudah login → kembali ke halaman asal
 * hanya bila milik role yang sama, selain itu ke dashboard sendiri. Inilah satu-satunya
 * tempat pengalihan setelah login.
 */
export function PublicOnly() {
  const session = useSession();
  const location = useLocation();

  if (session === null) return <Outlet />;
  const { role } = session.user;
  const from = readFrom(location.state);
  const target = from !== null && belongsTo(role, from) ? from : homePath[role];
  return <Navigate to={target} replace />;
}

// `location.state` bisa berisi apa saja (mis. dari history lama), jadi dicek bentuknya.
function readFrom(state: unknown): string | null {
  if (
    typeof state === "object" &&
    state !== null &&
    "from" in state &&
    typeof state.from === "string"
  ) {
    return state.from;
  }
  return null;
}
