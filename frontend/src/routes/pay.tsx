import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useParams } from "react-router";

import { CheckoutCard } from "@/components/payment/checkout-card";
import { CheckoutReceipt } from "@/components/payment/checkout-receipt";
import { PayPanel } from "@/components/payment/pay-panel";
import { ProblemAlert } from "@/components/problem-alert";
import { QueryError } from "@/components/query-error";
import { Skeleton } from "@/components/ui/skeleton";
import { useCountdown } from "@/hooks/use-countdown";
import { isFinalOutcome, useIdempotencyKey } from "@/hooks/use-idempotency-key";
import { DEFAULT_RETRY_AFTER_SECONDS } from "@/hooks/use-server-error";
import { ErrorCode, isApiError } from "@/lib/api-error";
import { checkoutQuery, payInvoice, paymentKeys } from "@/lib/payment-api";
import { isUuid } from "@/lib/uuid";
import { walletKeys, walletQuery } from "@/lib/wallet-api";

const toDashboard = { to: "/user", label: "Ke dashboard" };

/**
 * Penolakan yang berarti keadaan invoice sudah berubah (kedaluwarsa, dibayar akun lain,
 * di-refund, hilang). Invoice dimuat ulang, jadi kartu menampilkan keadaan barunya sendiri.
 */
function invoiceChanged(err: unknown): boolean {
  return (
    isApiError(err, ErrorCode.PaymentExpired) ||
    isApiError(err, ErrorCode.PaymentAlreadyPaid) ||
    isApiError(err, ErrorCode.PaymentNotFound)
  );
}

/**
 * Halaman bayar invoice `/pay/:id` (`checkout_url` dari backend). Merchant membagikan tautan ini
 * ke pembayar; siapa pun yang login sebagai user dan memegang tautannya boleh membuka.
 */
export function CheckoutPage() {
  const { id = "" } = useParams();

  return (
    <section className="flex max-w-xl flex-col gap-6">
      <h1 className="text-2xl font-semibold tracking-tight">Bayar Invoice</h1>
      {isUuid(id) ? (
        // key: invoice lain = data dan aksi baru, tidak ada sisa state dari invoice sebelumnya.
        <Invoice key={id} id={id} />
      ) : (
        <ProblemAlert
          title="Tautan pembayaran tidak valid"
          action={toDashboard}
        >
          Alamat ini tidak memuat ID invoice yang benar. Periksa lagi tautan
          dari merchant.
        </ProblemAlert>
      )}
    </section>
  );
}

/** Pesan untuk panel bayar. 429 tidak diberi pesan: `FormAlert` menampilkan hitung mundur. */
function errorMessage(err: Error | null): string | undefined {
  if (err === null || isApiError(err, ErrorCode.RateLimited)) return undefined;
  // Bukan ApiError berarti bug di frontend, bukan jawaban server.
  return isApiError(err) ? err.message : "Terjadi kesalahan. Coba lagi.";
}

function Invoice({ id }: { id: string }) {
  const queryClient = useQueryClient();
  const invoice = useQuery(checkoutQuery(id));
  const wallet = useQuery(walletQuery());
  const idempotency = useIdempotencyKey();
  const countdown = useCountdown();

  const pay = useMutation({
    // Satu niat = satu invoice: kirim ulang invoice yang sama = key sama.
    mutationFn: () => payInvoice(id, idempotency.keyFor(id)),
    onSuccess: () => {
      idempotency.reset();
      // Saldo, riwayat, dan status invoice dibaca ulang dari server.
      void queryClient.invalidateQueries({ queryKey: walletKeys.all });
      void queryClient.invalidateQueries({
        queryKey: paymentKeys.checkout(id),
      });
    },
    onError: (err) => {
      idempotency.settle(err);
      if (isApiError(err, ErrorCode.RateLimited)) {
        countdown.start(err.retryAfter ?? DEFAULT_RETRY_AFTER_SECONDS);
      }
      if (isApiError(err, ErrorCode.InsufficientBalance)) {
        // Saldo yang tampil mungkin sudah basi (mis. dipakai di tab lain).
        void queryClient.invalidateQueries({ queryKey: walletKeys.all });
      }
      if (invoiceChanged(err)) {
        void queryClient.invalidateQueries({
          queryKey: paymentKeys.checkout(id),
        });
      }
    },
  });

  if (invoice.data === undefined) {
    if (invoice.isPending) {
      return <Skeleton aria-label="Memuat invoice" className="h-72" />;
    }
    if (isApiError(invoice.error, ErrorCode.PaymentNotFound)) {
      return (
        <ProblemAlert title="Invoice tidak ditemukan" action={toDashboard}>
          Tidak ada invoice dengan ID ini. Periksa lagi tautan dari merchant.
        </ProblemAlert>
      );
    }
    return (
      <QueryError
        title="Invoice gagal dimuat"
        error={invoice.error}
        onRetry={() => {
          void invoice.refetch();
        }}
      />
    );
  }

  if (pay.isSuccess) {
    return (
      <CheckoutReceipt
        receipt={pay.data.receipt}
        merchantName={invoice.data.merchant_name}
        replayed={pay.data.replayed}
      />
    );
  }

  const error = pay.error;
  return (
    <CheckoutCard invoice={invoice.data}>
      <PayPanel
        amount={invoice.data.amount}
        wallet={wallet.data}
        paying={pay.isPending}
        message={errorMessage(error)}
        retryIn={countdown.secondsLeft}
        canRetry={error !== null && !isFinalOutcome(error)}
        needsTopup={isApiError(error, ErrorCode.InsufficientBalance)}
        onPay={() => {
          pay.mutate();
        }}
      />
    </CheckoutCard>
  );
}
