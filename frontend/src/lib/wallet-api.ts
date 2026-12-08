import { infiniteQueryOptions, queryOptions } from "@tanstack/react-query";

import { api, apiWithHeaders } from "@/lib/api-client";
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

/**
 * `POST /api/v1/wallet/topup`: top-up pending + sesi pembayaran Midtrans. Saldo BELUM berubah;
 * baru bertambah setelah Midtrans mengonfirmasi pembayaran. Tanpa Idempotency-Key: retry paling
 * buruk hanya membuat top-up pending baru tanpa uang berpindah.
 */
export interface CreatedTopup {
  topup_id: string;
  order_id: string;
  amount: Money;
  currency: "IDR";
  status: "pending";
  snap_token: string;
  redirect_url: string;
  expires_at: string;
  created_at: string;
}

export function createTopup(amount: Money): Promise<CreatedTopup> {
  return api<CreatedTopup>("/wallet/topup", {
    method: "POST",
    body: { amount },
  });
}

/** `POST /api/v1/wallet/topup/simulated`: struk top-up simulasi, saldo sudah bertambah. */
export interface SimulatedTopup {
  reference_id: string;
  wallet_id: string;
  amount: Money;
  balance_after: Money;
  currency: "IDR";
  created_at: string;
}

/** Hasil POST ber-Idempotency-Key: `replayed` true bila backend memutar ulang jawaban lama. */
export interface IdempotentResult<T> {
  receipt: T;
  replayed: boolean;
}

/**
 * POST mutasi uang. Kiriman ulang dengan key yang sama tidak diproses dua kali; bila backend
 * memutar ulang jawaban request sebelumnya, header `Idempotent-Replayed: true` ikut terkirim.
 */
async function idempotentPost<T>(
  path: string,
  body: unknown,
  idempotencyKey: string,
): Promise<IdempotentResult<T>> {
  const { data, headers } = await apiWithHeaders<T>(path, {
    method: "POST",
    body,
    headers: { "Idempotency-Key": idempotencyKey },
  });
  return {
    receipt: data,
    replayed: headers.get("Idempotent-Replayed") === "true",
  };
}

/** Top-up simulasi (jalur cadangan demo). Saldo langsung bertambah. */
export function simulateTopup(
  amount: Money,
  idempotencyKey: string,
): Promise<IdempotentResult<SimulatedTopup>> {
  return idempotentPost("/wallet/topup/simulated", { amount }, idempotencyKey);
}

/**
 * `POST /api/v1/wallet/transfer`: struk transfer. `balance_after` adalah saldo PENGIRIM; saldo
 * penerima tidak pernah dikirim ke pengirim.
 */
export interface Transfer {
  reference_id: string;
  from_wallet_id: string;
  to_wallet_id: string;
  amount: Money;
  balance_after: Money;
  currency: "IDR";
  created_at: string;
}

export function transfer(
  input: { to_wallet_id: string; amount: Money },
  idempotencyKey: string,
): Promise<IdempotentResult<Transfer>> {
  return idempotentPost("/wallet/transfer", input, idempotencyKey);
}

/**
 * `GET /api/v1/wallet/topups/{id}`: status top-up Midtrans milik user ini (T3.4a). `pending` bisa
 * berubah; `paid`, `failed`, dan `expired` sudah final. Top-up milik orang lain dijawab 404, sama
 * dengan ID yang tidak ada.
 */
export interface TopupStatus {
  topup_id: string;
  order_id: string;
  amount: Money;
  currency: "IDR";
  status: "pending" | "paid" | "failed" | "expired";
  expires_at: string;
  /** null kecuali `paid`. */
  paid_at: string | null;
  created_at: string;
}

/**
 * Di luar `walletKeys.all` dengan sengaja: setelah top-up `paid`, `walletKeys.all` di-invalidate
 * dan status yang sudah final tidak perlu ikut diminta ulang. Dibuang bersama cache lain saat
 * sesi berganti (`bindSessionToCache`).
 */
export const topupKeys = {
  all: ["topup"] as const,
  detail: (id: string) => [...topupKeys.all, id] as const,
};

export const topupStatusQuery = (id: string) =>
  queryOptions({
    queryKey: topupKeys.detail(id),
    queryFn: ({ signal }) =>
      api<TopupStatus>(`/wallet/topups/${encodeURIComponent(id)}`, { signal }),
  });
