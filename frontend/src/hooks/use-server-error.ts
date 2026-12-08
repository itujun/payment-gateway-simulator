import { useCallback } from "react";
import type { FieldValues, Path, UseFormReturn } from "react-hook-form";

import { useCountdown } from "@/hooks/use-countdown";
import { ErrorCode, isApiError } from "@/lib/api-error";
import type { ApiError } from "@/lib/api-error";

/** 429 tanpa `Retry-After` (seharusnya tidak terjadi; backend selalu mengirimnya) → tahan 60 detik. */
export const DEFAULT_RETRY_AFTER_SECONDS = 60;

/**
 * Menempelkan error dari server ke form react-hook-form:
 * - 429 → hitung mundur (`retryIn`), tombol submit ditahan sampai habis;
 * - error milik satu field (`fieldFor`, mis. email sudah terdaftar) → di bawah field itu;
 * - selainnya → `errors.root.server`, tampil di `FormAlert`.
 *
 * Backend tidak mengirim nama field di error, jadi pemetaan ke field diputuskan per form
 * dari `error.code`.
 */
export function useServerError<T extends FieldValues>(
  form: UseFormReturn<T>,
  fieldFor?: (err: ApiError) => Path<T> | undefined,
) {
  const { secondsLeft, start } = useCountdown();

  const handle = useCallback(
    (err: unknown) => {
      if (isApiError(err, ErrorCode.RateLimited)) {
        start(err.retryAfter ?? DEFAULT_RETRY_AFTER_SECONDS);
        return;
      }
      // Bukan ApiError berarti bug di frontend (mis. JSON rusak dari kode kita sendiri).
      const message = isApiError(err)
        ? err.message
        : "Terjadi kesalahan. Coba lagi.";
      const field = isApiError(err) ? fieldFor?.(err) : undefined;
      if (field !== undefined) {
        form.setError(
          field,
          { type: "server", message },
          { shouldFocus: true },
        );
      } else {
        form.setError("root.server", { type: "server", message });
      }
    },
    [form, fieldFor, start],
  );

  return {
    handle,
    retryIn: secondsLeft,
    message: form.formState.errors.root?.server?.message,
  };
}
