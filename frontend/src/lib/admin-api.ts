import { infiniteQueryOptions } from "@tanstack/react-query";
import type { InfiniteData } from "@tanstack/react-query";

import { api } from "@/lib/api-client";
import type { CursorPage } from "@/lib/api-client";
import type { Money } from "@/lib/money";
import type { Role } from "@/lib/session";

/** Baris per halaman daftar admin (backend menerima 1–100, bawaan 20). */
export const ADMIN_PAGE_SIZE = 20;

/** Satu baris `GET /api/v1/admin/users`. */
export interface AdminAccount {
  id: string;
  email: string;
  role: Role;
  is_active: boolean;
  created_at: string;
  updated_at: string;
  /** Terisi untuk role user. */
  wallet: { id: string; balance: Money; currency: "IDR" } | null;
  /** Terisi untuk role merchant. */
  merchant: {
    id: string;
    business_name: string;
    balance: Money;
    currency: "IDR";
  } | null;
}

/** Filter daftar akun. Kosong = tanpa filter. */
export interface AccountFilters {
  role: Role | "";
  /** Potongan email; backend mencocokkan huruf kecil, di bagian mana pun. */
  q: string;
}

/**
 * Semua key data admin diawali `adminKeys.all`, jadi satu `invalidateQueries` cukup untuk membaca
 * ulang semuanya. Cache ikut dibuang saat sesi berakhir (`bindSessionToCache`).
 */
export const adminKeys = {
  all: ["admin"] as const,
  accounts: () => [...adminKeys.all, "accounts"] as const,
  accountList: (filters: AccountFilters) =>
    [...adminKeys.accounts(), filters] as const,
  transactions: (filters: AdminTransactionFilters) =>
    [...adminKeys.all, "transactions", filters] as const,
};

function accountsPath(filters: AccountFilters, cursor?: string): string {
  const params = new URLSearchParams({ limit: String(ADMIN_PAGE_SIZE) });
  if (filters.role) params.set("role", filters.role);
  if (filters.q) params.set("q", filters.q);
  if (cursor) params.set("cursor", cursor);
  return `/admin/users?${params}`;
}

/** Semua akun platform, terbaru lebih dulu, per halaman (cursor). Satu cache per filter. */
export const accountsQuery = (filters: AccountFilters) =>
  infiniteQueryOptions({
    queryKey: adminKeys.accountList(filters),
    queryFn: ({ pageParam, signal }) =>
      api<CursorPage<AdminAccount>>(accountsPath(filters, pageParam), {
        signal,
      }),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (page) => page.next_cursor ?? undefined,
  });

/** `PATCH /api/v1/admin/users/{id}/status`: akun setelah statusnya diubah. */
export interface AccountStatus {
  id: string;
  email: string;
  role: "user" | "merchant";
  is_active: boolean;
  updated_at: string;
}

/**
 * Aktifkan atau nonaktifkan akun user/merchant. Tanpa Idempotency-Key: tidak ada uang yang
 * berpindah, dan mengirim status yang sama dua kali menghasilkan keadaan yang sama. Menonaktifkan
 * juga mencabut semua refresh token akun itu di server.
 */
export function setAccountStatus(
  id: string,
  isActive: boolean,
): Promise<AccountStatus> {
  return api<AccountStatus>(`/admin/users/${encodeURIComponent(id)}/status`, {
    method: "PATCH",
    body: { is_active: isActive },
  });
}

/**
 * Menimpa satu akun di semua halaman yang sudah dimuat (semua kombinasi filter), tanpa request
 * baru. Objek lama tidak diubah: halaman dan baris yang berubah disalin, sisanya dipakai ulang.
 */
export function patchAccountPages(
  data: InfiniteData<CursorPage<AdminAccount>> | undefined,
  status: AccountStatus,
): InfiniteData<CursorPage<AdminAccount>> | undefined {
  if (!data) return data;
  return {
    ...data,
    pages: data.pages.map((page) => ({
      ...page,
      data: page.data.map((account) =>
        account.id === status.id
          ? {
              ...account,
              is_active: status.is_active,
              updated_at: status.updated_at,
            }
          : account,
      ),
    })),
  };
}

/** Semua jenis baris ledger: jenis wallet ditambah jenis milik merchant (`payment_in`, `refund_out`). */
export type LedgerType =
  | "topup"
  | "topup_simulated"
  | "transfer_in"
  | "transfer_out"
  | "payment_in"
  | "payment_out"
  | "refund_in"
  | "refund_out";

/** Satu baris `GET /api/v1/admin/transactions`. */
export interface AdminTransaction {
  id: string;
  type: LedgerType;
  direction: "credit" | "debit";
  amount: Money;
  balance_after: Money;
  currency: "IDR";
  reference_id: string;
  /** Invoice yang dibayar atau di-refund; null untuk top-up dan transfer. */
  payment_id: string | null;
  /** `id` = ID wallet atau merchant (bukan ID akun), nilai yang sama dengan filter pemilik. */
  owner: { kind: "wallet" | "merchant"; id: string; email: string };
  created_at: string;
}

/** Pemilik baris ledger untuk filter: tepat satu wallet ATAU satu merchant (backend menolak keduanya). */
export type LedgerOwner = { kind: "wallet" | "merchant"; id: string };

export interface AdminTransactionFilters {
  /** Kosong = semua jenis; beberapa jenis digabung "atau" oleh backend. */
  types: LedgerType[];
  owner: LedgerOwner | null;
  /** RFC3339 dengan offset WIB; `from` ikut, `to` tidak ikut. */
  from?: string;
  to?: string;
}

function transactionsPath(
  filters: AdminTransactionFilters,
  cursor?: string,
): string {
  const params = new URLSearchParams({ limit: String(ADMIN_PAGE_SIZE) });
  for (const type of filters.types) params.append("type", type);
  if (filters.owner) params.set(`${filters.owner.kind}_id`, filters.owner.id);
  if (filters.from) params.set("from", filters.from);
  if (filters.to) params.set("to", filters.to);
  if (cursor) params.set("cursor", cursor);
  return `/admin/transactions?${params}`;
}

/** Ledger seluruh platform, terbaru lebih dulu, per halaman (cursor). Satu cache per filter. */
export const adminTransactionsQuery = (filters: AdminTransactionFilters) =>
  infiniteQueryOptions({
    queryKey: adminKeys.transactions(filters),
    queryFn: ({ pageParam, signal }) =>
      api<CursorPage<AdminTransaction>>(transactionsPath(filters, pageParam), {
        signal,
      }),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (page) => page.next_cursor ?? undefined,
  });

/** Alamat daftar transaksi satu pemilik, dipakai tautan dari daftar akun. */
export function ownerTransactionsPath(owner: LedgerOwner): string {
  return `/admin/transactions?${owner.kind}_id=${encodeURIComponent(owner.id)}`;
}
