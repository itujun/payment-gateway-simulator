import { keepPreviousData, useInfiniteQuery } from "@tanstack/react-query";
import { RefreshCwIcon, WebhookIcon, XIcon } from "lucide-react";

import { WebhookItem } from "@/components/admin/webhook-item";
import { InfiniteList } from "@/components/infinite-list";
import { Button } from "@/components/ui/button";
import {
  Empty,
  EmptyContent,
  EmptyDescription,
  EmptyHeader,
  EmptyMedia,
  EmptyTitle,
} from "@/components/ui/empty";
import { Skeleton } from "@/components/ui/skeleton";
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";
import { useUrlFilters } from "@/hooks/use-url-filters";
import { adminWebhooksQuery } from "@/lib/admin-api";
import type { WebhookFilters } from "@/lib/admin-api";
import type { WebhookStatus } from "@/lib/merchant-api";
import { isUuid } from "@/lib/uuid";

const statuses = [
  { value: "all", label: "Semua" },
  { value: "failed", label: "Gagal" },
  { value: "retrying", label: "Dicoba ulang" },
  { value: "pending", label: "Antre" },
  { value: "delivered", label: "Terkirim" },
] as const satisfies readonly {
  value: WebhookStatus | "all";
  label: string;
}[];

/** Filter dari URL (`?status=failed&merchant_id=...`); nilai tak dikenal diabaikan. */
function useWebhookFilters() {
  const { get, update } = useUrlFilters<"status" | "merchant_id">();
  const status =
    statuses.find((s) => s.value === get("status"))?.value ?? "all";
  const merchantId = isUuid(get("merchant_id")) ? get("merchant_id") : "";
  const filters: WebhookFilters = {
    status: status === "all" ? "" : status,
    merchantId,
  };
  return { status, filters, update };
}

/**
 * Event webhook seluruh merchant. Pengiriman berjalan di worker, jadi statusnya berubah tanpa ada
 * yang menekan apa pun di halaman ini: tombol "Muat ulang" membaca daftar terbaru.
 */
export function WebhookList() {
  const { status, filters, update } = useWebhookFilters();
  const query = useInfiniteQuery({
    ...adminWebhooksQuery(filters),
    placeholderData: keepPreviousData,
  });
  const merchantName = filters.merchantId
    ? query.data?.pages[0]?.data.find(
        (w) => w.merchant_id === filters.merchantId,
      )?.merchant_name
    : undefined;
  const active = filters.status !== "" || filters.merchantId !== "";
  const reset = () => {
    update({ status: "", merchant_id: "" });
  };

  return (
    <div className="flex flex-col gap-4">
      <div className="flex flex-col gap-3">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <ToggleGroup
            type="single"
            variant="outline"
            size="sm"
            aria-label="Status pengiriman"
            className="flex-wrap justify-start"
            value={status}
            onValueChange={(value) => {
              // Klik ulang status yang aktif mengirim "" → kembali ke "Semua".
              update({ status: value === "all" ? "" : value });
            }}
          >
            {statuses.map((s) => (
              <ToggleGroupItem key={s.value} value={s.value}>
                {s.label}
              </ToggleGroupItem>
            ))}
          </ToggleGroup>
          <Button
            variant="outline"
            size="sm"
            disabled={query.isFetching}
            onClick={() => {
              void query.refetch();
            }}
          >
            <RefreshCwIcon aria-hidden />
            {query.isFetching ? "Memuat..." : "Muat ulang"}
          </Button>
        </div>

        {filters.merchantId && (
          <div className="flex flex-wrap items-center gap-2 text-sm">
            <span className="text-muted-foreground">Merchant:</span>
            <span className="font-medium break-all">
              {merchantName ?? (
                <code className="font-mono">{filters.merchantId}</code>
              )}
            </span>
            <Button
              variant="ghost"
              size="sm"
              aria-label="Hapus filter merchant"
              onClick={() => {
                update({ merchant_id: "" });
              }}
            >
              <XIcon aria-hidden />
            </Button>
          </div>
        )}
        {active && (
          <Button
            variant="ghost"
            size="sm"
            className="self-start"
            onClick={reset}
          >
            Reset filter
          </Button>
        )}
      </div>

      <InfiniteList
        query={query}
        label="Daftar webhook"
        errorTitle="Log webhook gagal dimuat"
        skeleton={
          <div aria-label="Memuat webhook" className="flex flex-col gap-3">
            {Array.from({ length: 4 }, (_, i) => (
              <Skeleton key={i} className="h-20" />
            ))}
          </div>
        }
        empty={
          <Empty className="border">
            <EmptyHeader>
              <EmptyMedia variant="icon">
                <WebhookIcon />
              </EmptyMedia>
              <EmptyTitle>Tidak ada webhook</EmptyTitle>
              <EmptyDescription>
                {active
                  ? "Tidak ada event yang cocok dengan filter ini."
                  : "Event muncul setelah invoice dibayar atau di-refund."}
              </EmptyDescription>
            </EmptyHeader>
            {active && (
              <EmptyContent>
                <Button variant="outline" size="sm" onClick={reset}>
                  Reset filter
                </Button>
              </EmptyContent>
            )}
          </Empty>
        }
      >
        {(w) => (
          <WebhookItem
            key={w.id}
            webhook={w}
            onMerchant={(merchantId) => {
              update({ merchant_id: merchantId });
            }}
          />
        )}
      </InfiniteList>
    </div>
  );
}
