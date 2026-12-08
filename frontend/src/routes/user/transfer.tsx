import { zodResolver } from "@hookform/resolvers/zod";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { useForm } from "react-hook-form";

import { Card, CardContent } from "@/components/ui/card";
import { TransferForm } from "@/components/wallet/transfer-form";
import { TransferReceipt } from "@/components/wallet/transfer-receipt";
import { TransferReview } from "@/components/wallet/transfer-review";
import { isFinalOutcome, useIdempotencyKey } from "@/hooks/use-idempotency-key";
import { useServerError } from "@/hooks/use-server-error";
import { ErrorCode, isApiError } from "@/lib/api-error";
import type { ApiError } from "@/lib/api-error";
import { transferSchema } from "@/lib/transfer-schema";
import type { TransferInput, TransferValues } from "@/lib/transfer-schema";
import { transfer, walletKeys, walletQuery } from "@/lib/wallet-api";

/** Error server milik satu field: user kembali ke langkah isi form, pesan di bawah field itu. */
function fieldFor(err: ApiError): keyof TransferInput | undefined {
  switch (err.code) {
    case ErrorCode.RecipientNotFound:
    case ErrorCode.SelfTransfer:
      return "to_wallet_id";
    case ErrorCode.InsufficientBalance:
    case ErrorCode.BalanceLimitExceeded:
    case ErrorCode.ValidationError:
      return "amount";
    default:
      return undefined;
  }
}

/**
 * Transfer P2P dalam tiga langkah: isi form → periksa ringkasan → struk. Satu `useForm` untuk
 * seluruh halaman, jadi isi form tetap ada saat kembali dari ringkasan ("Ubah") atau saat server
 * menolak salah satu field.
 */
export function TransferPage() {
  const wallet = useQuery(walletQuery());
  const queryClient = useQueryClient();
  const form = useForm<TransferInput, unknown, TransferValues>({
    resolver: zodResolver(transferSchema),
    defaultValues: { to_wallet_id: "", amount: "" },
  });
  const serverError = useServerError(form, fieldFor);
  const idempotency = useIdempotencyKey();
  const [review, setReview] = useState<TransferValues | null>(null);

  const send = useMutation({
    // Key ditentukan isi (tujuan + nominal): kirim ulang isi yang sama = key sama.
    mutationFn: (values: TransferValues) =>
      transfer(values, idempotency.keyFor(values)),
    onSuccess: () => {
      idempotency.reset();
      // Saldo dan riwayat dibaca ulang dari server, tidak dihitung di browser.
      void queryClient.invalidateQueries({ queryKey: walletKeys.all });
    },
    onError: (err) => {
      idempotency.settle(err);
      if (isApiError(err, ErrorCode.InsufficientBalance)) {
        // Saldo yang tampil mungkin sudah basi (mis. transfer dari tab lain).
        void queryClient.invalidateQueries({ queryKey: walletKeys.all });
      }
      if (isApiError(err) && fieldFor(err) !== undefined) setReview(null);
      serverError.handle(err);
    },
  });

  function startOver() {
    form.reset();
    send.reset();
    setReview(null);
  }

  return (
    <section className="flex max-w-xl flex-col gap-6">
      <h1 className="text-2xl font-semibold tracking-tight">Transfer</h1>
      {send.isSuccess ? (
        <TransferReceipt
          receipt={send.data.receipt}
          replayed={send.data.replayed}
          onAgain={startOver}
        />
      ) : review !== null ? (
        <TransferReview
          values={review}
          sending={send.isPending}
          serverMessage={serverError.message}
          retryIn={serverError.retryIn}
          canResend={send.isError && !isFinalOutcome(send.error)}
          onEdit={() => {
            form.clearErrors("root.server");
            send.reset();
            setReview(null);
          }}
          onSend={() => {
            form.clearErrors("root.server");
            send.mutate(review);
          }}
        />
      ) : (
        <Card>
          <CardContent>
            <TransferForm
              form={form}
              wallet={wallet.data}
              serverMessage={serverError.message}
              retryIn={serverError.retryIn}
              onReview={setReview}
            />
          </CardContent>
        </Card>
      )}
    </section>
  );
}
