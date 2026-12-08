import type { ReactNode } from "react";
import { Link, useRouteError } from "react-router";

import { Button } from "@/components/ui/button";
import { useSession } from "@/hooks/use-session";
import { homePath } from "@/lib/roles";

// Layar satu pesan di tengah halaman: dipakai saat belum ada layout (memulihkan sesi,
// error) dan untuk halaman yang tidak ditemukan.
function CenteredMessage({
  title,
  children,
}: {
  title: string;
  children?: ReactNode;
}) {
  return (
    <main className="flex min-h-svh flex-col items-center justify-center gap-4 p-6 text-center">
      <h1 className="text-2xl font-semibold tracking-tight">{title}</h1>
      {children}
    </main>
  );
}

/** Kode halaman pertama (lazy) sedang diunduh, sebelum route mana pun bisa dirender. */
export function LoadingScreen() {
  return (
    <CenteredMessage title="PayWaySim">
      <p className="text-muted-foreground" role="status">
        Memuat...
      </p>
    </CenteredMessage>
  );
}

export function RestoringScreen() {
  return (
    <CenteredMessage title="PayWaySim">
      <p className="text-muted-foreground" role="status">
        Memulihkan sesi...
      </p>
    </CenteredMessage>
  );
}

/** Refresh gagal sementara (server sibuk, jaringan putus). Sesi mungkin masih sah, jadi bukan ke login. */
export function RestoreFailedScreen({ onRetry }: { onRetry: () => void }) {
  return (
    <CenteredMessage title="Server belum bisa dihubungi">
      <p className="max-w-md text-muted-foreground">
        Sesi kamu mungkin masih aktif. Coba lagi sebentar lagi.
      </p>
      <Button onClick={onRetry}>Coba lagi</Button>
    </CenteredMessage>
  );
}

export function NotFoundPage() {
  const session = useSession();
  const target = session === null ? "/login" : homePath[session.user.role];
  return (
    <CenteredMessage title="Halaman tidak ditemukan">
      <p className="text-muted-foreground">
        Alamat ini tidak ada di PayWaySim.
      </p>
      <Button asChild variant="outline">
        <Link to={target}>
          {session === null ? "Ke halaman login" : "Ke dashboard"}
        </Link>
      </Button>
    </CenteredMessage>
  );
}

/** Ditampilkan di dalam layout: user sudah login, tetapi halaman ini milik role lain. */
export function ForbiddenPage({ home }: { home: string }) {
  return (
    <section className="flex flex-col items-start gap-3">
      <h1 className="text-2xl font-semibold tracking-tight">Akses ditolak</h1>
      <p className="text-muted-foreground">Halaman ini bukan untuk akunmu.</p>
      <Button asChild variant="outline">
        <Link to={home}>Ke dashboard</Link>
      </Button>
    </section>
  );
}

/** `errorElement` route: error saat render yang tidak tertangkap di tempat lain. */
export function RouteErrorPage() {
  const error = useRouteError();
  console.error(error);
  return (
    <CenteredMessage title="Terjadi kesalahan">
      <p className="text-muted-foreground">
        Halaman gagal ditampilkan. Muat ulang untuk mencoba lagi.
      </p>
      <Button onClick={() => window.location.reload()}>Muat ulang</Button>
    </CenteredMessage>
  );
}
