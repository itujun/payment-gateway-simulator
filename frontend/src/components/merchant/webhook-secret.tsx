import { useMutation } from "@tanstack/react-query";
import { CircleAlertIcon, EyeIcon, EyeOffIcon } from "lucide-react";
import { useId } from "react";

import { CopyButton } from "@/components/copy-button";
import { Alert, AlertDescription } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { isApiError } from "@/lib/api-error";
import { fetchWebhookSecret } from "@/lib/merchant-api";

/**
 * Webhook secret disembunyikan sampai diminta. Secret disimpan terenkripsi (bukan hash) di
 * backend, jadi bisa dibuka kapan saja; tetap tidak dimuat otomatis supaya rahasia tidak lewat
 * jaringan atau tampil di layar tanpa alasan. "Sembunyikan" membuang nilainya dari memori.
 */
export function WebhookSecret() {
  const labelId = useId();
  // Mutation, bukan query: dijalankan hanya saat tombol diklik dan hasilnya tidak masuk cache.
  const reveal = useMutation({ mutationFn: fetchWebhookSecret });
  const secret = reveal.data?.webhook_secret;

  return (
    <div className="flex flex-col gap-2">
      {/* Teks biasa + aria-labelledby: input-nya baru ada setelah secret dibuka. */}
      <p id={labelId} className="text-sm font-medium">
        Webhook secret
      </p>
      {secret === undefined ? (
        <Button
          type="button"
          variant="outline"
          className="self-start"
          disabled={reveal.isPending}
          onClick={() => {
            reveal.mutate();
          }}
        >
          <EyeIcon aria-hidden />
          {reveal.isPending ? "Membuka..." : "Tampilkan secret"}
        </Button>
      ) : (
        <div className="flex flex-wrap gap-2">
          <Input
            aria-labelledby={labelId}
            readOnly
            value={secret}
            className="min-w-0 flex-1 basis-56 font-mono text-xs"
            onFocus={(e) => {
              e.currentTarget.select();
            }}
          />
          <CopyButton value={secret} />
          <Button
            type="button"
            variant="ghost"
            onClick={() => {
              reveal.reset();
            }}
          >
            <EyeOffIcon aria-hidden />
            Sembunyikan
          </Button>
        </div>
      )}
      {reveal.isError && (
        <Alert variant="destructive">
          <CircleAlertIcon aria-hidden />
          <AlertDescription>
            {isApiError(reveal.error)
              ? reveal.error.message
              : "Secret gagal dibuka. Coba lagi."}
          </AlertDescription>
        </Alert>
      )}
      <p className="text-xs text-muted-foreground">
        Pakai di server kamu untuk memeriksa header{" "}
        <code>PayWaySim-Signature</code> (HMAC-SHA256 dari timestamp dan body
        webhook). Jangan taruh di kode frontend.
      </p>
    </div>
  );
}
