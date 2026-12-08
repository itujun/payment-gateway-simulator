import { useQuery } from "@tanstack/react-query";
import { useState } from "react";

import { InvoiceCreated } from "@/components/merchant/invoice-created";
import { InvoiceForm } from "@/components/merchant/invoice-form";
import { QueryError } from "@/components/query-error";
import { Card, CardContent } from "@/components/ui/card";
import { Skeleton } from "@/components/ui/skeleton";
import type { IdempotentResult } from "@/lib/api-client";
import { merchantProfileQuery } from "@/lib/merchant-api";
import type { CreatedPayment } from "@/lib/merchant-api";

/**
 * `/merchant/payments/new`: buat invoice lalu bagikan tautan bayarnya. Profil dibaca dulu untuk
 * tahu apakah merchant sudah punya callback URL bawaan.
 */
export function NewPaymentPage() {
  const profile = useQuery(merchantProfileQuery());
  const [created, setCreated] =
    useState<IdempotentResult<CreatedPayment> | null>(null);

  return (
    <section className="flex max-w-xl flex-col gap-6">
      <h1 className="text-2xl font-semibold tracking-tight">Buat invoice</h1>
      {created !== null ? (
        <InvoiceCreated
          payment={created.receipt}
          replayed={created.replayed}
          onAgain={() => {
            setCreated(null);
          }}
        />
      ) : profile.isPending ? (
        <Skeleton className="h-96" aria-label="Memuat profil merchant" />
      ) : profile.isError ? (
        <QueryError
          title="Profil merchant gagal dimuat"
          error={profile.error}
          onRetry={() => {
            void profile.refetch();
          }}
        />
      ) : (
        <Card>
          <CardContent>
            <InvoiceForm
              defaultCallback={profile.data.callback_url}
              onCreated={setCreated}
            />
          </CardContent>
        </Card>
      )}
    </section>
  );
}
