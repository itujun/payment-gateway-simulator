import { infiniteQueryOptions, queryOptions } from "@tanstack/react-query";

import { api } from "@/lib/api-client";
import type { CursorPage } from "@/lib/api-client";
import type { Money } from "@/lib/money";

/** `GET /api/v1/wallet`. `id` adalah nomor wallet yang dibagikan untuk menerima transfer. */
export interface Wallet {
  id: string;
  balance: Money;
  currency: "IDR";
}

/** Jenis transaksi yang bisa muncul di wallet user (jenis milik merchant tidak pernah ada di sini). */
export type WalletTransactionType =
  | "topup"
  | "topup_simulated"
  | "transfer_in"
  | "transfer_out"
  | "payment_out"
  | "refund_in";

/** Satu baris `GET /api/v1/wallet/transactions`. `direction` dihitung backend dari jenisnya. */
export interface WalletTransaction {
  id: string;
  type: WalletTransactionType;
  direction: "credit" | "debit";
  amount: Money;
  balance_after: Money;
  currency: "IDR";
  reference_id: string;
  created_at: string;
}

export interface TransactionFilters {
  /** Kosong = semua jenis; beberapa jenis digabung "atau" oleh backend. */
  types: WalletTransactionType[];
  /** RFC3339 dengan offset; `from` ikut, `to` tidak ikut. */
  from?: string;
  to?: string;
}

/** Baris per halaman riwayat (backend menerima 1–100, bawaan 20). */
export const HISTORY_PAGE_SIZE = 20;

/**
 * Semua key data wallet diawali `walletKeys.all`. Setelah mutasi saldo (top-up T3.4, transfer
 * T3.5), panggil `invalidateQueries({ queryKey: walletKeys.all })`: saldo dan riwayat selalu dibaca
 * ulang dari server, tidak pernah dihitung sendiri di browser.
 */
export const walletKeys = {
  all: ["wallet"] as const,
  balance: () => [...walletKeys.all, "balance"] as const,
  transactions: (filters: TransactionFilters) =>
    [...walletKeys.all, "transactions", filters] as const,
};

export const walletQuery = () =>
  queryOptions({
    queryKey: walletKeys.balance(),
    queryFn: ({ signal }) => api<Wallet>("/wallet", { signal }),
  });

/** Query string riwayat. `URLSearchParams` meng-encode `+` di offset waktu menjadi `%2B`. */
function historyQuery(filters: TransactionFilters, cursor?: string): string {
  const params = new URLSearchParams({ limit: String(HISTORY_PAGE_SIZE) });
  for (const type of filters.types) params.append("type", type);
  if (filters.from) params.set("from", filters.from);
  if (filters.to) params.set("to", filters.to);
  if (cursor) params.set("cursor", cursor);
  return params.toString();
}

/**
 * Riwayat per halaman (keyset). Setiap kombinasi filter punya cache sendiri; halaman berikutnya
 * diminta dengan `next_cursor` halaman terakhir, dan berhenti saat `next_cursor` null.
 */
export const transactionsQuery = (filters: TransactionFilters) =>
  infiniteQueryOptions({
    queryKey: walletKeys.transactions(filters),
    queryFn: ({ pageParam, signal }) =>
      api<CursorPage<WalletTransaction>>(
        `/wallet/transactions?${historyQuery(filters, pageParam)}`,
        { signal },
      ),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (page) => page.next_cursor ?? undefined,
  });
