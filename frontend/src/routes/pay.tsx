import { useQuery } from "@tanstack/react-query";
import { useParams } from "react-router";

import { CheckoutCard } from "@/components/payment/checkout-card";
import { ProblemAlert } from "@/components/problem-alert";
import { QueryError } from "@/components/query-error";
import { Skeleton } from "@/components/ui/skeleton";
import { ErrorCode, isApiError } from "@/lib/api-error";
import { checkoutQuery } from "@/lib/payment-api";
import { isUuid } from "@/lib/uuid";

const toDashboard = { to: "/user", label: "Ke dashboard" };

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

function Invoice({ id }: { id: string }) {
  const invoice = useQuery(checkoutQuery(id));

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

  return <CheckoutCard invoice={invoice.data} />;
}
