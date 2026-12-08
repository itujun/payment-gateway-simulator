import { zodResolver } from "@hookform/resolvers/zod";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useId } from "react";
import { Controller, useForm } from "react-hook-form";

import { FormAlert } from "@/components/form/form-alert";
import { TextField } from "@/components/form/text-field";
import { Button } from "@/components/ui/button";
import {
  FieldDescription,
  FieldGroup,
  FieldLegend,
  FieldSet,
} from "@/components/ui/field";
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";
import { isFinalOutcome, useIdempotencyKey } from "@/hooks/use-idempotency-key";
import { useServerError } from "@/hooks/use-server-error";
import type { IdempotentResult } from "@/lib/api-client";
import { ErrorCode, isApiError } from "@/lib/api-error";
import { createPayment, merchantKeys } from "@/lib/merchant-api";
import type { CreatedPayment } from "@/lib/merchant-api";
import {
  DEFAULT_EXPIRY,
  EXPIRY_PRESETS,
  invoiceSchema,
} from "@/lib/merchant-schema";
import type { InvoiceInput, InvoiceValues } from "@/lib/merchant-schema";

/**
 * Form buat invoice dari dashboard. Tidak ada uang yang berpindah, jadi tanpa langkah ringkasan;
 * Idempotency-Key tetap wajib supaya klik ganda atau kiriman ulang tidak membuat invoice ganda.
 * `defaultCallback` dibaca sekali saat form dibuat: menentukan apakah callback URL wajib diisi.
 */
export function InvoiceForm({
  defaultCallback,
  onCreated,
}: {
  defaultCallback: string | null;
  onCreated: (result: IdempotentResult<CreatedPayment>) => void;
}) {
  const form = useForm<InvoiceInput, unknown, InvoiceValues>({
    resolver: zodResolver(invoiceSchema(defaultCallback !== null)),
    defaultValues: {
      amount: "",
      description: "",
      callback_url: "",
      expires_in: DEFAULT_EXPIRY,
    },
  });
  // Selain CALLBACK_URL_REQUIRED, pesan server (mis. "callback_url wajib memakai https") tampil di
  // atas form: kodenya VALIDATION_ERROR untuk semua field, jadi field-nya tidak bisa dipastikan.
  const serverError = useServerError(form, (err) =>
    isApiError(err, ErrorCode.CallbackURLRequired) ? "callback_url" : undefined,
  );
  const idempotency = useIdempotencyKey();
  const queryClient = useQueryClient();
  const expiryLabelId = useId();

  const create = useMutation({
    // Key ditentukan isi form: isi yang sama dikirim ulang = key sama = tidak ada invoice ganda.
    mutationFn: (values: InvoiceValues) =>
      createPayment(values, idempotency.keyFor(values)),
    onSuccess: (result) => {
      // Saat ini form diganti kartu hasil lalu dibuat ulang (key baru dengan sendirinya); reset
      // tetap dipanggil supaya aturan "key baru setelah sukses" tidak bergantung susunan halaman.
      idempotency.reset();
      // Daftar invoice di dashboard dibaca ulang dari server.
      void queryClient.invalidateQueries({ queryKey: merchantKeys.all });
      onCreated(result);
    },
    onError: (err) => {
      idempotency.settle(err);
      if (isApiError(err, ErrorCode.CallbackURLRequired)) {
        // Profil di cache mungkin basi (mis. callback bawaan belum pernah diatur sejak dibaca).
        void queryClient.invalidateQueries({
          queryKey: merchantKeys.profile(),
        });
      }
      serverError.handle(err);
    },
  });

  return (
    <form
      noValidate
      onSubmit={(e) => {
        void form.handleSubmit((values) => {
          form.clearErrors("root.server");
          create.mutate(values);
        })(e);
      }}
    >
      <FieldGroup>
        <FormAlert
          message={serverError.message}
          retryIn={serverError.retryIn}
        />
        <TextField
          control={form.control}
          name="amount"
          label="Nominal (Rp)"
          inputMode="decimal"
          autoComplete="off"
          placeholder="25.000"
          description="Contoh: 25.000 atau 25.000,50."
        />
        <TextField
          control={form.control}
          name="description"
          label="Deskripsi (opsional)"
          autoComplete="off"
          placeholder="Kopi susu 2 gelas"
          description="Tampil di halaman bayar pelanggan. Maksimal 255 karakter."
        />
        <TextField
          control={form.control}
          name="callback_url"
          label={
            defaultCallback === null
              ? "Callback URL"
              : "Callback URL (opsional)"
          }
          type="url"
          inputMode="url"
          autoComplete="off"
          spellCheck={false}
          placeholder={defaultCallback ?? "https://toko.example/webhook"}
          className="font-mono text-xs"
          description={
            defaultCallback === null
              ? "Wajib: belum ada callback URL bawaan. Atur di dashboard supaya tidak perlu diisi setiap kali."
              : "Kosongkan untuk memakai callback URL bawaan."
          }
        />
        <Controller
          control={form.control}
          name="expires_in"
          render={({ field }) => (
            <FieldSet>
              <FieldLegend variant="label" id={expiryLabelId}>
                Masa berlaku
              </FieldLegend>
              <ToggleGroup
                type="single"
                variant="outline"
                size="sm"
                aria-labelledby={expiryLabelId}
                className="flex-wrap justify-start"
                value={field.value}
                onValueChange={(value) => {
                  // Klik ulang pilihan aktif mengirim "": pilihan tetap, tidak dikosongkan.
                  if (value !== "") field.onChange(value);
                }}
              >
                {EXPIRY_PRESETS.map((p) => (
                  <ToggleGroupItem key={p.value} value={p.value}>
                    {p.label}
                  </ToggleGroupItem>
                ))}
              </ToggleGroup>
              <FieldDescription>
                Setelah lewat, invoice tidak bisa dibayar.
              </FieldDescription>
            </FieldSet>
          )}
        />
        {create.isError && !isFinalOutcome(create.error) && (
          <p className="text-sm text-muted-foreground">
            Aman dikirim ulang: isi yang sama memakai Idempotency-Key yang sama,
            jadi invoice tidak akan dibuat dua kali.
          </p>
        )}
        <Button
          type="submit"
          size="lg"
          disabled={create.isPending || serverError.retryIn > 0}
        >
          {create.isPending ? "Membuat..." : "Buat invoice"}
        </Button>
      </FieldGroup>
    </form>
  );
}
