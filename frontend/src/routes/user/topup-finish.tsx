import { useQuery, useQueryClient } from "@tanstack/react-query";
import { CircleAlertIcon } from "lucide-react";
import { useEffect, useState } from "react";
import type { ReactNode } from "react";
import { Link, useSearchParams } from "react-router";

import { QueryError } from "@/components/query-error";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { TopupStatusCard } from "@/components/wallet/topup-status-card";
import { ErrorCode, isApiError } from "@/lib/api-error";
import { isUuid } from "@/lib/uuid";
import { topupStatusQuery, walletKeys } from "@/lib/wallet-api";

/** Jeda antar pemeriksaan selama status `pending`. */
export const POLL_INTERVAL_MS = 3_000;
/**
 * Lama pemeriksaan otomatis. User VA/QRIS bisa kembali sebelum membayar, jadi status bisa
 * `pending` berjam-jam; polling tanpa batas terus memakan jatah `user-read` (60/menit, dipakai
 * bersama `/me` dan `/wallet`). Setelah ini, user memeriksa sendiri lewat tombol "Cek lagi".
 */
export const POLL_WINDOW_MS = 120_000;

/**
 * Tujuan browser setelah Snap (`MIDTRANS_FINISH_URL`): `/user/topups/finish?order_id=...`.
 * `order_id` = ID top-up (T1.13a). Midtrans juga menempelkan `transaction_status` dan
 * `status_code`, tetapi keduanya sengaja diabaikan: siapa pun bisa mengetik URL ini, jadi status
 * hanya dibaca dari server kita, yang sudah menanyakannya ke Midtrans.
 */
export function TopupFinishPage() {
  const [params] = useSearchParams();
  const orderId = params.get("order_id");

  return (
    <section className="flex max-w-xl flex-col gap-6">
      <h1 className="text-2xl font-semibold tracking-tight">Status Top-up</h1>
      {orderId !== null && isUuid(orderId) ? (
        // key: order lain = pemeriksaan baru (jendela 2 menit dimulai lagi).
        <TopupWatcher key={orderId} id={orderId} />
      ) : (
        <Problem title="Tautan status tidak lengkap">
          Alamat ini tidak memuat order ID yang benar. Buka lagi dari halaman
          top-up.
        </Problem>
      )}
    </section>
  );
}

function TopupWatcher({ id }: { id: string }) {
  const queryClient = useQueryClient();
  const [watching, setWatching] = useState(true);

  // Jendela pemeriksaan otomatis; "Cek lagi" membukanya lagi (watching false → true).
  useEffect(() => {
    if (!watching) return;
    const timer = setTimeout(() => {
      setWatching(false);
    }, POLL_WINDOW_MS);
    return () => {
      clearTimeout(timer);
    };
  }, [watching]);

  const topup = useQuery({
    ...topupStatusQuery(id),
    // Berhenti saat final atau jendela habis. Saat tab disembunyikan TanStack Query juga
    // berhenti sendiri (`refetchIntervalInBackground` bawaan false).
    refetchInterval: (query) =>
      watching && query.state.data?.status === "pending"
        ? POLL_INTERVAL_MS
        : false,
  });

  // Saldo dan riwayat dibaca ulang dari server, tidak pernah dihitung di browser.
  const status = topup.data?.status;
  useEffect(() => {
    if (status === "paid") {
      void queryClient.invalidateQueries({ queryKey: walletKeys.all });
    }
  }, [status, queryClient]);

  if (topup.data === undefined) {
    if (topup.isPending) {
      return <Skeleton aria-label="Memuat status top-up" className="h-72" />;
    }
    // 404 TOPUP_NOT_FOUND: tidak ada atau milik orang lain (jawabannya sengaja sama).
    // 404 NOT_FOUND: Midtrans dimatikan, route-nya tidak dipasang.
    if (
      isApiError(topup.error, ErrorCode.TopupNotFound) ||
      isApiError(topup.error, ErrorCode.NotFound)
    ) {
      return (
        <Problem title="Top-up tidak ditemukan">
          Top-up ini tidak ada di akunmu.
        </Problem>
      );
    }
    return (
      <QueryError
        title="Status top-up gagal dimuat"
        error={topup.error}
        onRetry={() => {
          void topup.refetch();
        }}
      />
    );
  }

  return (
    <TopupStatusCard
      topup={topup.data}
      watching={watching}
      checking={topup.isFetching}
      refreshFailed={topup.isRefetchError}
      onCheckAgain={() => {
        setWatching(true);
        void topup.refetch();
      }}
    />
  );
}

function Problem({ title, children }: { title: string; children: ReactNode }) {
  return (
    <Alert>
      <CircleAlertIcon aria-hidden />
      <AlertTitle>{title}</AlertTitle>
      <AlertDescription>
        <p>{children}</p>
        <Button asChild variant="outline" size="sm" className="mt-2">
          <Link to="/user/topup">Ke halaman top-up</Link>
        </Button>
      </AlertDescription>
    </Alert>
  );
}
