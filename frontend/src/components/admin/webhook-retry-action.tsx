import { useMutation, useQueryClient } from "@tanstack/react-query";
import type { InfiniteData } from "@tanstack/react-query";

import { Button } from "@/components/ui/button";
import { adminKeys, patchPages, retryWebhook } from "@/lib/admin-api";
import type { AdminWebhook } from "@/lib/admin-api";
import type { CursorPage } from "@/lib/api-client";
import { isApiError } from "@/lib/api-error";

/**
 * Kirim ulang event yang sudah menyerah (`failed`). Server hanya menjadwalkan ulang; worker yang
 * mengirim, jadi hasil pengirimannya baru terlihat setelah daftar dibaca ulang.
 */
export function WebhookRetryAction({ webhook }: { webhook: AdminWebhook }) {
  const queryClient = useQueryClient();

  const retry = useMutation({
    mutationFn: () => retryWebhook(webhook.id),
    onSuccess: (updated) => {
      // 1) Langsung terlihat: baris ini jadi "dicoba ulang" di semua daftar yang sudah dimuat.
      queryClient.setQueriesData<InfiniteData<CursorPage<AdminWebhook>>>(
        { queryKey: adminKeys.webhooks() },
        (data) => patchPages(data, updated.id, updated),
      );
      // 2) Lalu dibaca ulang: filter daftar ini MEMAKAI status (mis. `?status=failed`), jadi baris
      //    yang statusnya berubah mungkin tidak termasuk daftar itu lagi. Beda dengan daftar akun
      //    (T3.10a), yang filternya tidak memakai status.
      void queryClient.invalidateQueries({ queryKey: adminKeys.webhooks() });
    },
    onError: () => {
      // 404/409: keadaan di layar sudah basi (mis. admin lain sudah mengirim ulang).
      void queryClient.invalidateQueries({ queryKey: adminKeys.webhooks() });
    },
  });

  if (webhook.status !== "failed") return null;

  return (
    <div className="flex flex-col items-start gap-2">
      {retry.isError && (
        <p role="alert" className="text-sm text-destructive">
          {isApiError(retry.error)
            ? retry.error.message
            : "Kirim ulang gagal. Coba lagi."}
        </p>
      )}
      <Button
        size="sm"
        variant="outline"
        disabled={retry.isPending}
        onClick={() => {
          retry.mutate();
        }}
      >
        {retry.isPending ? "Menjadwalkan..." : "Kirim ulang"}
      </Button>
    </div>
  );
}
