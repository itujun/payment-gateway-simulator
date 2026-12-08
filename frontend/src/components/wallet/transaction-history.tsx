import { keepPreviousData, useInfiniteQuery } from "@tanstack/react-query";
import { ReceiptTextIcon } from "lucide-react";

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
import { TransactionItem } from "@/components/wallet/transaction-item";
import { useUrlFilters } from "@/hooks/use-url-filters";
import { isInvalidRange, isValidDay, wibDayRange } from "@/lib/datetime";
import { transactionsQuery } from "@/lib/wallet-api";
import type {
  TransactionFilters,
  WalletTransactionType,
} from "@/lib/wallet-api";

/** Kategori filter. Satu kategori bisa berisi beberapa jenis (backend menggabungkannya "atau"). */
const categories = [
  { value: "all", label: "Semua", types: [] },
  { value: "topup", label: "Top-up", types: ["topup", "topup_simulated"] },
  { value: "transfer_in", label: "Transfer masuk", types: ["transfer_in"] },
  { value: "transfer_out", label: "Transfer keluar", types: ["transfer_out"] },
  { value: "payment", label: "Pembayaran", types: ["payment_out"] },
  { value: "refund", label: "Refund", types: ["refund_in"] },
] as const satisfies readonly {
  value: string;
  label: string;
  types: readonly WalletTransactionType[];
}[];

/**
 * Filter dibaca dari URL (`/user?type=topup&from=2026-12-01&to=2026-12-07`). Nilai yang tidak
 * dikenal (mis. diketik manual) diabaikan, bukan dikirim ke backend lalu ditolak 400.
 */
function useHistoryFilters() {
  const { get, update } = useUrlFilters<"type" | "from" | "to">();
  const category =
    categories.find((c) => c.value === get("type")) ?? categories[0];
  const fromDay = isValidDay(get("from")) ? get("from") : "";
  const toDay = isValidDay(get("to")) ? get("to") : "";

  const filters: TransactionFilters = {
    types: [...category.types],
    ...wibDayRange(fromDay, toDay),
  };
  const active = category.value !== "all" || fromDay !== "" || toDay !== "";
  return { category: category.value, fromDay, toDay, filters, active, update };
}

export function TransactionHistory() {
  const { category, fromDay, toDay, filters, active, update } =
    useHistoryFilters();
  const invalidRange = isInvalidRange(fromDay, toDay);
  const query = useInfiniteQuery({
    ...transactionsQuery(filters),
    // Rentang terbalik tidak dikirim: backend pasti menolaknya.
    enabled: !invalidRange,
    // Saat filter berganti, daftar lama tetap tampil (redup) sampai hasil baru datang.
    placeholderData: keepPreviousData,
  });
  const reset = () => {
    update({ type: "", from: "", to: "" });
  };

  return (
    <section aria-labelledby="history-title" className="flex flex-col gap-4">
      <h2 id="history-title" className="text-lg font-semibold">
        Riwayat transaksi
      </h2>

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
          errorTitle="Riwayat gagal dimuat"
          skeleton={
            <div aria-label="Memuat riwayat" className="flex flex-col gap-3">
              {Array.from({ length: 4 }, (_, i) => (
                <Skeleton key={i} className="h-12" />
              ))}
            </div>
          }
          empty={
            <Empty className="border">
              <EmptyHeader>
                <EmptyMedia variant="icon">
                  <ReceiptTextIcon />
                </EmptyMedia>
                <EmptyTitle>
                  {active ? "Tidak ada transaksi" : "Belum ada transaksi"}
                </EmptyTitle>
                <EmptyDescription>
                  {active
                    ? "Tidak ada transaksi yang cocok dengan filter ini."
                    : "Top-up, transfer, dan pembayaran akan muncul di sini."}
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
          {(tx) => <TransactionItem key={tx.id} tx={tx} />}
        </InfiniteList>
      )}
    </section>
  );
}
