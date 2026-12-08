import { useQuery } from "@tanstack/react-query";

import { QueryError } from "@/components/query-error";
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import { Skeleton } from "@/components/ui/skeleton";
import { formatIDR } from "@/lib/money";
import { merchantProfileQuery } from "@/lib/merchant-api";

/**
 * Nama bisnis dan saldo merchant. Saldo selalu dari server: bertambah saat invoice dibayar,
 * berkurang saat refund. Dibaca ulang saat tab kembali difokus (bawaan TanStack Query).
 */
export function MerchantBalanceCard() {
  const { data, error, isPending, refetch } = useQuery(merchantProfileQuery());

  if (error) {
    return (
      <QueryError
        title="Profil merchant gagal dimuat"
        error={error}
        onRetry={() => {
          void refetch();
        }}
      />
    );
  }

  return (
    <Card>
      <CardHeader>
        <CardDescription>
          {isPending ? (
            <Skeleton className="h-4 w-32" aria-label="Memuat profil" />
          ) : (
            data.business_name
          )}
        </CardDescription>
        <CardTitle>
          {isPending ? (
            <Skeleton className="h-9 w-48" aria-label="Memuat saldo" />
          ) : (
            <p
              className="text-3xl font-semibold tabular-nums"
              aria-live="polite"
            >
              {formatIDR(data.balance)}
            </p>
          )}
        </CardTitle>
      </CardHeader>
      <CardContent>
        <p className="text-xs text-muted-foreground">
          Saldo merchant: hasil pembayaran invoice dikurangi refund.
        </p>
      </CardContent>
    </Card>
  );
}
