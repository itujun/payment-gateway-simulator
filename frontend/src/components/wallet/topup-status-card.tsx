import {
  CircleCheckIcon,
  CircleXIcon,
  ClockAlertIcon,
  LoaderCircleIcon,
} from "lucide-react";
import type { LucideIcon } from "lucide-react";
import { Link } from "react-router";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Card,
  CardContent,
  CardDescription,
  CardFooter,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import { cn } from "@/lib/utils";
import { formatDateTime } from "@/lib/datetime";
import { formatIDR } from "@/lib/money";
import type { TopupStatus } from "@/lib/wallet-api";

/** Tampilan per status. Hanya `pending` yang bisa berubah; tiga lainnya final. */
const views: Record<
  TopupStatus["status"],
  { icon: LucideIcon; title: string; description: string; tone: string }
> = {
  pending: {
    icon: LoaderCircleIcon,
    title: "Menunggu pembayaran",
    description:
      "Selesaikan pembayaran di Midtrans. Saldo bertambah setelah Midtrans mengonfirmasi pembayaranmu.",
    tone: "animate-spin text-muted-foreground",
  },
  paid: {
    icon: CircleCheckIcon,
    title: "Top-up berhasil",
    description: "Pembayaran diterima dan saldo sudah bertambah.",
    tone: "text-emerald-700 dark:text-emerald-400",
  },
  expired: {
    icon: ClockAlertIcon,
    title: "Masa bayar habis",
    description:
      "Top-up ini tidak dibayar sebelum batas waktunya. Saldo tidak berubah.",
    tone: "text-amber-700 dark:text-amber-400",
  },
  failed: {
    icon: CircleXIcon,
    title: "Top-up gagal",
    description: "Pembayaran ditolak atau dibatalkan. Saldo tidak berubah.",
    tone: "text-destructive",
  },
};

/**
 * Status satu top-up Midtrans. `watching`: halaman masih memeriksa otomatis; bila false dan
 * status masih `pending`, user diberi tombol "Cek lagi" (`onCheckAgain`).
 */
export function TopupStatusCard({
  topup,
  watching,
  checking,
  refreshFailed,
  onCheckAgain,
}: {
  topup: TopupStatus;
  watching: boolean;
  /** Request status sedang berjalan (tombol "Cek lagi" dikunci). */
  checking: boolean;
  /** Pemeriksaan terakhir gagal; data yang tampil adalah hasil sebelumnya. */
  refreshFailed: boolean;
  onCheckAgain: () => void;
}) {
  const view = views[topup.status];
  const Icon = view.icon;
  const pending = topup.status === "pending";
  const final = !pending;

  return (
    <Card>
      {/* aria-live: pembaca layar mengumumkan saat status berubah dari menunggu ke final. */}
      <CardHeader aria-live="polite">
        <CardTitle className="flex flex-wrap items-center gap-2">
          <Icon aria-hidden className={cn("size-5", view.tone)} />
          {view.title}
          <Badge variant="outline">Midtrans</Badge>
        </CardTitle>
        <CardDescription>{view.description}</CardDescription>
      </CardHeader>
      <CardContent className="flex flex-col gap-4">
        <dl className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-6 gap-y-2 text-sm">
          <dt className="text-muted-foreground">Nominal</dt>
          <dd className="font-semibold tabular-nums">
            {formatIDR(topup.amount)}
          </dd>
          <dt className="text-muted-foreground">Dibuat</dt>
          <dd>
            <time dateTime={topup.created_at}>
              {formatDateTime(topup.created_at)}
            </time>
          </dd>
          {pending && (
            <>
              <dt className="text-muted-foreground">Bayar sebelum</dt>
              <dd>
                <time dateTime={topup.expires_at}>
                  {formatDateTime(topup.expires_at)}
                </time>
              </dd>
            </>
          )}
          {topup.paid_at !== null && (
            <>
              <dt className="text-muted-foreground">Dibayar</dt>
              <dd>
                <time dateTime={topup.paid_at}>
                  {formatDateTime(topup.paid_at)}
                </time>
              </dd>
            </>
          )}
          <dt className="text-muted-foreground">Order ID</dt>
          <dd>
            <code className="text-xs break-all">{topup.order_id}</code>
          </dd>
        </dl>
        {pending && (
          <div className="flex flex-col items-start gap-2 text-sm text-muted-foreground">
            {watching ? (
              <p role="status">Status diperiksa otomatis setiap 3 detik.</p>
            ) : (
              <p role="status">
                Pemeriksaan otomatis berhenti. Sudah membayar? Klik Cek lagi.
              </p>
            )}
            {refreshFailed && (
              <p className="text-destructive">
                Pemeriksaan terakhir gagal; status di atas mungkin belum
                terbaru.
              </p>
            )}
            {!watching && (
              <Button
                size="sm"
                variant="outline"
                disabled={checking}
                onClick={onCheckAgain}
              >
                Cek lagi
              </Button>
            )}
          </div>
        )}
      </CardContent>
      <CardFooter className="flex flex-wrap gap-2">
        <Button asChild variant={final ? "default" : "outline"}>
          <Link to="/user">Kembali ke dashboard</Link>
        </Button>
        {(topup.status === "expired" || topup.status === "failed") && (
          <Button asChild variant="outline">
            <Link to="/user/topup">Top-up lagi</Link>
          </Button>
        )}
      </CardFooter>
    </Card>
  );
}
