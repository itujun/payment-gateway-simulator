import { useInfiniteQuery } from "@tanstack/react-query";
import { Undo2Icon } from "lucide-react";

import { InfiniteList } from "@/components/infinite-list";
import { RefundItem } from "@/components/merchant/refund-item";
import {
  Empty,
  EmptyDescription,
  EmptyHeader,
  EmptyMedia,
  EmptyTitle,
} from "@/components/ui/empty";
import { Skeleton } from "@/components/ui/skeleton";
import { merchantRefundsQuery } from "@/lib/merchant-api";

/** Riwayat refund merchant ini (berhasil dan gagal), terbaru lebih dulu. */
export function RefundList() {
  const query = useInfiniteQuery(merchantRefundsQuery());

  return (
    <InfiniteList
      query={query}
      label="Daftar refund"
      errorTitle="Riwayat refund gagal dimuat"
      skeleton={
        <div aria-label="Memuat riwayat refund" className="flex flex-col gap-3">
          {Array.from({ length: 3 }, (_, i) => (
            <Skeleton key={i} className="h-14" />
          ))}
        </div>
      }
      empty={
        <Empty className="border">
          <EmptyHeader>
            <EmptyMedia variant="icon">
              <Undo2Icon />
            </EmptyMedia>
            <EmptyTitle>Belum ada refund</EmptyTitle>
            <EmptyDescription>
              Refund invoice yang sudah dibayar akan muncul di sini, termasuk
              yang gagal.
            </EmptyDescription>
          </EmptyHeader>
        </Empty>
      }
    >
      {(r) => <RefundItem key={r.refund_id} refund={r} />}
    </InfiniteList>
  );
}
