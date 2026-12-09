import { keepPreviousData, useInfiniteQuery } from "@tanstack/react-query";
import { ReceiptTextIcon, XIcon } from "lucide-react";

import { AdminTransactionItem } from "@/components/admin/admin-transaction-item";
import { DateRangeFields } from "@/components/date-range-fields";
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
import { adminTransactionsQuery } from "@/lib/admin-api";
import type {
  AdminTransactionFilters,
  LedgerOwner,
  LedgerType,
} from "@/lib/admin-api";
import { isInvalidRange, isValidDay, wibDayRange } from "@/lib/datetime";
import { isUuid } from "@/lib/uuid";

/** Kategori filter; setiap kategori mencakup sisi masuk dan keluar (backend menggabung "atau"). */
const categories = [
  { value: "all", label: "Semua", types: [] },
  { value: "topup", label: "Top-up", types: ["topup", "topup_simulated"] },
  {
    value: "transfer",
    label: "Transfer",
    types: ["transfer_in", "transfer_out"],
  },
  {
    value: "payment",
    label: "Pembayaran",
    types: ["payment_in", "payment_out"],
  },
  { value: "refund", label: "Refund", types: ["refund_in", "refund_out"] },
] as const satisfies readonly {
  value: string;
  label: string;
  types: readonly LedgerType[];
}[];

type FilterKey = "type" | "wallet_id" | "merchant_id" | "from" | "to";

/**
 * Pemilik dari URL. Backend menolak `wallet_id` dan `merchant_id` bersamaan, jadi bila keduanya
 * ada (tautan diketik manual) yang dipakai hanya `wallet_id`. ID yang bukan UUID diabaikan.
 */
function ownerFrom(get: (key: FilterKey) => string): LedgerOwner | null {
  if (isUuid(get("wallet_id"))) return { kind: "wallet", id: get("wallet_id") };
  if (isUuid(get("merchant_id")))
    return { kind: "merchant", id: get("merchant_id") };
  return null;
}

/** Filter dari URL (`?type=payment&merchant_id=...&from=2026-12-01`); nilai tak dikenal diabaikan. */
function useAdminTransactionFilters() {
  const { get, update } = useUrlFilters<FilterKey>();
  const category =
    categories.find((c) => c.value === get("type")) ?? categories[0];
  const fromDay = isValidDay(get("from")) ? get("from") : "";
  const toDay = isValidDay(get("to")) ? get("to") : "";
  const owner = ownerFrom(get);
  const filters: AdminTransactionFilters = {
    types: [...category.types],
    owner,
    ...wibDayRange(fromDay, toDay),
  };
  const active =
    category.value !== "all" ||
    owner !== null ||
    fromDay !== "" ||
    toDay !== "";
  /** Satu pemilik saja di URL: memilih wallet menghapus merchant, dan sebaliknya. */
  const setOwner = (next: LedgerOwner | null) => {
    update({
      wallet_id: next?.kind === "wallet" ? next.id : "",
      merchant_id: next?.kind === "merchant" ? next.id : "",
    });
  };
  return {
    category: category.value,
    fromDay,
    toDay,
    owner,
    filters,
    active,
    update,
    setOwner,
  };
}

/** Semua baris ledger platform: filter jenis, pemilik, dan tanggal WIB di URL. */
export function AdminTransactionList() {
  const { category, fromDay, toDay, owner, filters, active, update, setOwner } =
    useAdminTransactionFilters();
  const invalidRange = isInvalidRange(fromDay, toDay);
  const query = useInfiniteQuery({
    ...adminTransactionsQuery(filters),
    // Rentang terbalik tidak dikirim: backend pasti menolaknya.
    enabled: !invalidRange,
    placeholderData: keepPreviousData,
  });
  // Email pemilik diambil dari baris yang sudah dimuat (semua baris milik pemilik itu).
  const ownerEmail = owner
    ? query.data?.pages[0]?.data.find((tx) => tx.owner.id === owner.id)?.owner
        .email
    : undefined;
  const reset = () => {
    update({ type: "", wallet_id: "", merchant_id: "", from: "", to: "" });
  };

  return (
    <div className="flex flex-col gap-4">
      <div className="flex flex-col gap-3">
        <ToggleGroup
          type="single"
          variant="outline"
          size="sm"
          aria-label="Jenis transaksi"
          className="flex-wrap justify-start"
          value={category}
          onValueChange={(value) => {
            // Klik ulang kategori yang aktif mengirim "" → kembali ke "Semua".
            update({ type: value === "all" ? "" : value });
          }}
        >
          {categories.map((c) => (
            <ToggleGroupItem key={c.value} value={c.value}>
              {c.label}
            </ToggleGroupItem>
          ))}
        </ToggleGroup>

        {owner && (
          <div className="flex flex-wrap items-center gap-2 text-sm">
            <span className="text-muted-foreground">
              Pemilik ({owner.kind === "wallet" ? "wallet" : "merchant"}):
            </span>
            <span className="font-medium break-all">
              {ownerEmail ?? <code className="font-mono">{owner.id}</code>}
            </span>
            <Button
              variant="ghost"
              size="sm"
              aria-label="Hapus filter pemilik"
              onClick={() => {
                setOwner(null);
              }}
            >
              <XIcon aria-hidden />
            </Button>
          </div>
        )}

        <div className="flex flex-wrap items-end gap-3">
          <DateRangeFields from={fromDay} to={toDay} onChange={update} />
          {active && (
            <Button variant="ghost" size="sm" onClick={reset}>
              Reset filter
            </Button>
          )}
        </div>
      </div>

      {!invalidRange && (
        <InfiniteList
          query={query}
          label="Daftar transaksi"
          errorTitle="Transaksi gagal dimuat"
          skeleton={
            <div aria-label="Memuat transaksi" className="flex flex-col gap-3">
              {Array.from({ length: 4 }, (_, i) => (
                <Skeleton key={i} className="h-16" />
              ))}
            </div>
          }
          empty={
            <Empty className="border">
              <EmptyHeader>
                <EmptyMedia variant="icon">
                  <ReceiptTextIcon />
                </EmptyMedia>
                <EmptyTitle>Tidak ada transaksi</EmptyTitle>
                <EmptyDescription>
                  {active
                    ? "Tidak ada transaksi yang cocok dengan filter ini."
                    : "Belum ada transaksi di platform."}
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
          {(tx) => (
            <AdminTransactionItem key={tx.id} tx={tx} onOwner={setOwner} />
          )}
        </InfiniteList>
      )}
    </div>
  );
}
