import { zodResolver } from "@hookform/resolvers/zod";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { useForm } from "react-hook-form";

import { FormAlert } from "@/components/form/form-alert";
import { TextField } from "@/components/form/text-field";
import { Button } from "@/components/ui/button";
import { isFinalOutcome, useIdempotencyKey } from "@/hooks/use-idempotency-key";
import { useServerError } from "@/hooks/use-server-error";
import { ErrorCode, isApiError } from "@/lib/api-error";
import type { IdempotentResult } from "@/lib/api-client";
import {
  merchantKeys,
  refundFailureLabel,
  refundPayment,
} from "@/lib/merchant-api";
import type { CreatedRefund, MerchantPayment } from "@/lib/merchant-api";
import { refundSchema } from "@/lib/merchant-schema";
import type { RefundValues } from "@/lib/merchant-schema";
import { formatIDR } from "@/lib/money";

/** Error yang berarti keadaan invoice di daftar sudah basi (mis. di-refund dari tab lain). */
const staleInvoiceCodes = [
  ErrorCode.PaymentAlreadyRefunded,
  ErrorCode.PaymentNotRefundable,
  ErrorCode.PaymentNotFound,
];

/** Hasil refund terakhir di baris invoice ini. */
function RefundResult({ result }: { result: IdempotentResult<CreatedRefund> }) {
  const { receipt, replayed } = result;
  const note = replayed ? " (jawaban dari kiriman sebelumnya)" : "";
  if (receipt.status === "succeeded") {
    return (
      <p
        role="status"
        className="text-sm text-emerald-700 dark:text-emerald-400"
      >
        Refund berhasil: {formatIDR(receipt.amount)} dikembalikan ke wallet
        pembeli{note}.
      </p>
    );
  }
  return (
    <p role="status" className="text-sm text-destructive">
      Refund gagal:{" "}
      {receipt.failure_code
        ? refundFailureLabel[receipt.failure_code]
        : "alasan tidak diketahui"}
      . Uang tidak berpindah dan invoice tetap Dibayar{note}.
    </p>
  );
}

/**
 * Tombol Refund di baris invoice `paid`: buka konfirmasi + alasan opsional, lalu
 * `POST /merchant/payments/{id}/refund` dengan Idempotency-Key. Refund selalu penuh.
 * Setelah dijawab, semua data merchant dibaca ulang (saldo, status invoice, riwayat refund);
 * hasilnya tetap tampil di baris walau status invoice berubah menjadi `refunded`.
 */
export function RefundAction({ payment }: { payment: MerchantPayment }) {
  const [open, setOpen] = useState(false);
  const form = useForm<RefundValues>({
    resolver: zodResolver(refundSchema),
    defaultValues: { reason: "" },
  });
  // VALIDATION_ERROR refund hanya untuk alasan (backend: "Alasan refund maksimal 255 karakter").
  const serverError = useServerError(form, (err) =>
    isApiError(err, ErrorCode.ValidationError) ? "reason" : undefined,
  );
  const idempotency = useIdempotencyKey();
  const queryClient = useQueryClient();

  const refund = useMutation({
    // ID invoice ikut menentukan key: alasan sama untuk invoice lain adalah niat lain.
    mutationFn: (values: RefundValues) =>
      refundPayment(
        payment.payment_id,
        values,
        idempotency.keyFor({ payment_id: payment.payment_id, ...values }),
      ),
    onSuccess: () => {
      // 201 juga untuk refund gagal: hasilnya pasti, jadi percobaan berikutnya memakai key baru.
      idempotency.reset();
      setOpen(false);
      form.reset();
      void queryClient.invalidateQueries({ queryKey: merchantKeys.all });
    },
    onError: (err) => {
      idempotency.settle(err);
      if (staleInvoiceCodes.some((code) => isApiError(err, code))) {
        void queryClient.invalidateQueries({ queryKey: merchantKeys.all });
      }
      serverError.handle(err);
    },
  });

  if (!open) {
    if (payment.status !== "paid" && !refund.data) return null;
    return (
      <div className="flex flex-wrap items-center gap-3">
        {refund.data && <RefundResult result={refund.data} />}
        {payment.status === "paid" && (
          <Button
            size="sm"
            variant="outline"
            onClick={() => {
              refund.reset();
              setOpen(true);
            }}
          >
            {refund.data ? "Coba refund lagi" : "Refund"}
          </Button>
        )}
      </div>
    );
  }

  return (
    <form
      noValidate
      aria-label={`Refund invoice ${payment.payment_id}`}
      className="flex flex-col gap-3 rounded-md border p-3"
      onSubmit={(e) => {
        void form.handleSubmit((values) => {
          form.clearErrors("root.server");
          refund.mutate(values);
        })(e);
      }}
    >
      <p className="text-sm">
        Refund penuh <b>{formatIDR(payment.amount)}</b> ke wallet pembeli? Saldo
        merchant berkurang sebesar itu dan tidak bisa dibatalkan.
      </p>
      <FormAlert message={serverError.message} retryIn={serverError.retryIn} />
      <TextField
        control={form.control}
        name="reason"
        label="Alasan (opsional)"
        autoComplete="off"
        placeholder="Barang rusak saat diterima"
        description="Ikut dikirim di webhook refund. Maksimal 255 karakter."
      />
      {refund.isError && !isFinalOutcome(refund.error) && (
        <p className="text-sm text-muted-foreground">
          Aman dikirim ulang: alasan yang sama memakai Idempotency-Key yang
          sama, jadi uang tidak akan dikembalikan dua kali.
        </p>
      )}
      <div className="flex flex-wrap gap-2">
        <Button
          type="submit"
          size="sm"
          variant="destructive"
          disabled={
            refund.isPending ||
            serverError.retryIn > 0 ||
            payment.status !== "paid"
          }
        >
          {refund.isPending ? "Memproses..." : "Ya, refund"}
        </Button>
        <Button
          type="button"
          size="sm"
          variant="outline"
          disabled={refund.isPending}
          onClick={() => {
            form.clearErrors();
            setOpen(false);
          }}
        >
          Batal
        </Button>
      </div>
    </form>
  );
}
