import { queryOptions } from "@tanstack/react-query";

import { api, idempotentPost } from "@/lib/api-client";
import type { IdempotentResult } from "@/lib/api-client";
import type { Money } from "@/lib/money";

/**
 * `GET /api/v1/payments/{id}`: invoice untuk halaman bayar. `status` sudah efektif: invoice
 * `pending` yang lewat `expires_at` dikirim `expired` walau scanner belum menandainya.
 * `paid_by_me` true bila invoice dibayar user ini (tetap true setelah `refunded`).
 */
export interface CheckoutPayment {
  payment_id: string;
  merchant_name: string;
  amount: Money;
  currency: "IDR";
  description: string | null;
  status: "pending" | "paid" | "expired" | "refunded";
  expires_at: string;
  /** null sampai invoice dibayar. */
  paid_at: string | null;
  paid_by_me: boolean;
}

/** Key invoice di halaman bayar. Dibuang bersama cache lain saat sesi berganti. */
export const paymentKeys = {
  all: ["payment"] as const,
  checkout: (id: string) => [...paymentKeys.all, "checkout", id] as const,
};

export const checkoutQuery = (id: string) =>
  queryOptions({
    queryKey: paymentKeys.checkout(id),
    queryFn: ({ signal }) =>
      api<CheckoutPayment>(`/payments/${encodeURIComponent(id)}`, { signal }),
  });

/**
 * `POST /api/v1/payments/{id}/pay`: struk pembayaran. `balance_after` adalah saldo wallet
 * pembayar tepat setelah membayar.
 */
export interface CheckoutResult {
  payment_id: string;
  status: "paid";
  amount: Money;
  currency: "IDR";
  paid_at: string;
  reference_id: string;
  wallet_id: string;
  balance_after: Money;
}

/**
 * Bayar invoice dengan saldo wallet. Tanpa body: invoice sudah menentukan nominal dan merchant.
 * Membayar ulang invoice yang sudah dibayar user ini mengembalikan struk yang sama tanpa
 * memotong saldo lagi, walau dengan key baru.
 */
export function payInvoice(
  id: string,
  idempotencyKey: string,
): Promise<IdempotentResult<CheckoutResult>> {
  return idempotentPost(
    `/payments/${encodeURIComponent(id)}/pay`,
    undefined,
    idempotencyKey,
  );
}
