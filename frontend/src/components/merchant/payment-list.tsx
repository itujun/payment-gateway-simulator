import { useInfiniteQuery } from "@tanstack/react-query";
import { ReceiptTextIcon } from "lucide-react";

import { InfiniteList } from "@/components/infinite-list";
import { PaymentItem } from "@/components/merchant/payment-item";
import {
  Empty,
  EmptyDescription,
  EmptyHeader,
  EmptyMedia,
  EmptyTitle,
} from "@/components/ui/empty";
import { Skeleton } from "@/components/ui/skeleton";
import { merchantPaymentsQuery } from "@/lib/merchant-api";

/** Invoice milik merchant ini, terbaru lebih dulu, dengan "Muat lebih banyak" (cursor). */
export function PaymentList() {
  const query = useInfiniteQuery(merchantPaymentsQuery());

  return (
    <section aria-labelledby="payments-title" className="flex flex-col gap-4">
      <h2 id="payments-title" className="text-lg font-semibold">
        Payment request
      </h2>
      <InfiniteList
        query={query}
        label="Daftar payment request"
        errorTitle="Payment request gagal dimuat"
        skeleton={
          <div
            aria-label="Memuat payment request"
            className="flex flex-col gap-3"
          >
            {Array.from({ length: 4 }, (_, i) => (
              <Skeleton key={i} className="h-14" />
            ))}
          </div>
        }
        empty={
          <Empty className="border">
            <EmptyHeader>
              <EmptyMedia variant="icon">
                <ReceiptTextIcon />
              </EmptyMedia>
              <EmptyTitle>Belum ada payment request</EmptyTitle>
              <EmptyDescription>
                Invoice yang dibuat lewat Payment API (API key) atau dashboard
                akan muncul di sini.
              </EmptyDescription>
            </EmptyHeader>
          </Empty>
        }
      >
        {(p) => <PaymentItem key={p.payment_id} payment={p} />}
      </InfiniteList>
    </section>
  );
}
