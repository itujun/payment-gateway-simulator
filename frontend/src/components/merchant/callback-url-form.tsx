import { zodResolver } from "@hookform/resolvers/zod";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { CircleCheckIcon } from "lucide-react";
import { useForm } from "react-hook-form";

import { FormAlert } from "@/components/form/form-alert";
import { TextField } from "@/components/form/text-field";
import { Button } from "@/components/ui/button";
import { FieldGroup } from "@/components/ui/field";
import { useServerError } from "@/hooks/use-server-error";
import { ErrorCode, isApiError } from "@/lib/api-error";
import { merchantKeys, updateCallbackURL } from "@/lib/merchant-api";
import { callbackUrlSchema } from "@/lib/merchant-schema";
import type { CallbackUrlValues } from "@/lib/merchant-schema";

/**
 * Callback URL default: dipakai invoice yang dibuat tanpa `callback_url` sendiri. Backend tidak
 * menerima nilai kosong, jadi sekali diatur hanya bisa diganti, tidak dihapus.
 */
export function CallbackUrlForm({ current }: { current: string | null }) {
  const form = useForm<CallbackUrlValues>({
    resolver: zodResolver(callbackUrlSchema),
    // `values` (bukan defaultValues): setiap kali profil di cache berubah, nilai tersimpan menjadi
    // titik awal form. Setelah Simpan berhasil (setQueryData), form kembali bersih dan tombol
    // Simpan mati lagi; bila profil dibaca ulang dari tab lain, isinya ikut berganti. Yang sedang
    // diketik user tidak ditimpa (keepDirtyValues).
    values: { callback_url: current ?? "" },
    resetOptions: { keepDirtyValues: true },
  });
  // VALIDATION_ERROR dari endpoint ini selalu tentang callback_url (https, IP privat, bentuk URL).
  const serverError = useServerError(form, (err) =>
    isApiError(err, ErrorCode.ValidationError) ? "callback_url" : undefined,
  );
  const queryClient = useQueryClient();

  const save = useMutation({
    mutationFn: ({ callback_url }: CallbackUrlValues) =>
      updateCallbackURL(callback_url),
    onSuccess: (profile) => {
      // Jawaban server = profil yang tersimpan; ditaruh langsung di cache, bukan ditebak.
      queryClient.setQueryData(merchantKeys.profile(), profile);
    },
    onError: serverError.handle,
  });

  const saved = save.isSuccess && !form.formState.isDirty;

  return (
    <form
      noValidate
      onSubmit={(e) => {
        void form.handleSubmit((values) => {
          save.mutate(values);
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
          name="callback_url"
          label="Callback URL"
          type="url"
          inputMode="url"
          autoComplete="off"
          spellCheck={false}
          placeholder="https://toko.example/webhook"
          className="font-mono text-xs"
          description={
            current === null
              ? "Belum diatur: setiap payment request wajib mengirim callback_url sendiri."
              : "Dipakai invoice baru yang dibuat tanpa callback_url. Invoice lama tetap memakai URL saat dibuat."
          }
        />
        <div className="flex flex-wrap items-center gap-3">
          <Button
            type="submit"
            disabled={
              !form.formState.isDirty ||
              save.isPending ||
              serverError.retryIn > 0
            }
          >
            {save.isPending ? "Menyimpan..." : "Simpan"}
          </Button>
          <p
            aria-live="polite"
            className="flex items-center gap-1.5 text-sm text-emerald-700 dark:text-emerald-400"
          >
            {saved && (
              <>
                <CircleCheckIcon aria-hidden className="size-4" />
                Callback URL tersimpan
              </>
            )}
          </p>
        </div>
      </FieldGroup>
    </form>
  );
}
