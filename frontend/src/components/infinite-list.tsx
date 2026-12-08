import type {
  InfiniteData,
  UseInfiniteQueryResult,
} from "@tanstack/react-query";
import type { ReactNode } from "react";

import { QueryError } from "@/components/query-error";
import { Button } from "@/components/ui/button";
import type { CursorPage } from "@/lib/api-client";
import { cn } from "@/lib/utils";

/**
 * Daftar keyset (cursor) dengan semua keadaannya: memuat, gagal (+ coba lagi), kosong, berisi,
 * halaman berikutnya gagal, dan "Muat lebih banyak". Saat filter berganti, daftar lama tetap tampil
 * redup sampai hasil baru datang (`placeholderData: keepPreviousData` di pemakai).
 */
export function InfiniteList<T>({
  query,
  label,
  errorTitle,
  skeleton,
  empty,
  children,
}: {
  query: UseInfiniteQueryResult<InfiniteData<CursorPage<T>>>;
  /** Nama daftar untuk pembaca layar, mis. "Daftar transaksi". */
  label: string;
  errorTitle: string;
  skeleton: ReactNode;
  empty: ReactNode;
  /** Satu `<li>` per item, lengkap dengan `key`. */
  children: (item: T) => ReactNode;
}) {
  const items = query.data?.pages.flatMap((page) => page.data) ?? [];

  if (query.isPending) return skeleton;
  // Halaman pertama gagal (belum ada isi sama sekali).
  if (query.isError && items.length === 0) {
    return (
      <QueryError
        title={errorTitle}
        error={query.error}
        onRetry={() => {
          void query.refetch();
        }}
      />
    );
  }
  if (items.length === 0) return empty;

  return (
    <div className="flex flex-col gap-3">
      <ul
        aria-label={label}
        aria-busy={query.isPlaceholderData}
        className={cn("divide-y", query.isPlaceholderData && "opacity-60")}
      >
        {items.map(children)}
      </ul>
      {query.isFetchNextPageError && (
        <QueryError
          title="Halaman berikutnya gagal dimuat"
          error={query.error}
          onRetry={() => {
            void query.fetchNextPage();
          }}
        />
      )}
      {query.hasNextPage && !query.isFetchNextPageError && (
        <Button
          variant="outline"
          disabled={query.isFetchingNextPage}
          onClick={() => {
            void query.fetchNextPage();
          }}
        >
          {query.isFetchingNextPage ? "Memuat..." : "Muat lebih banyak"}
        </Button>
      )}
    </div>
  );
}
