import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  CircleAlertIcon,
  RefreshCwIcon,
  TriangleAlertIcon,
} from "lucide-react";
import { useId, useState } from "react";

import { ApiKeyReveal } from "@/components/api-key-reveal";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import { Skeleton } from "@/components/ui/skeleton";
import { isApiError } from "@/lib/api-error";
import {
  merchantKeys,
  merchantProfileQuery,
  rotateAPIKey,
} from "@/lib/merchant-api";
import type { MerchantProfile } from "@/lib/merchant-api";

/**
 * Prefix API key + rotasi. Key asli hanya ada di jawaban rotasi, jadi ditampilkan sekali lewat
 * `ApiKeyReveal`; "Selesai" membuangnya dari memori (`reset`). Rotasi butuh konfirmasi karena key
 * lama langsung mati: server merchant yang masih memakainya akan ditolak sampai key diganti.
 */
export function ApiKeyCard() {
  const { data, isPending, isError } = useQuery(merchantProfileQuery());
  const [confirming, setConfirming] = useState(false);
  const prefixLabelId = useId();
  const queryClient = useQueryClient();

  const rotate = useMutation({
    mutationFn: rotateAPIKey,
    onSuccess: (key) => {
      setConfirming(false);
      // Prefix baru dari jawaban server; field lain profil tidak berubah karena rotasi.
      queryClient.setQueryData<MerchantProfile>(
        merchantKeys.profile(),
        (old) => old && { ...old, api_key_prefix: key.api_key_prefix },
      );
    },
  });

  // Error profil sudah ditampilkan kartu saldo.
  if (isError) return null;

  return (
    <Card>
      <CardHeader>
        <CardTitle>API key</CardTitle>
        <CardDescription>
          Dipakai server kamu untuk Payment API (header{" "}
          <code>Authorization: Bearer</code>).
        </CardDescription>
      </CardHeader>
      <CardContent className="flex flex-col gap-4">
        {rotate.data ? (
          <ApiKeyReveal
            apiKey={rotate.data.api_key}
            description="API key baru hanya ditampilkan sekali dan key lama sudah tidak berlaku. Ganti key di server kamu sekarang."
            continueLabel="Selesai"
            onContinue={() => {
              rotate.reset();
            }}
          />
        ) : (
          <>
            <div className="flex flex-col gap-1.5">
              <p className="text-sm font-medium" id={prefixLabelId}>
                Prefix key aktif
              </p>
              {isPending ? (
                <Skeleton className="h-9" />
              ) : (
                <code
                  aria-labelledby={prefixLabelId}
                  className="rounded-md border bg-muted px-3 py-2 font-mono text-sm"
                >
                  {data.api_key_prefix}…
                </code>
              )}
              <p className="text-xs text-muted-foreground">
                Server hanya menyimpan hash key, jadi key lengkap tidak bisa
                ditampilkan lagi. Lupa atau bocor? Buat key baru.
              </p>
            </div>

            {rotate.isError && (
              <Alert variant="destructive">
                <CircleAlertIcon aria-hidden />
                <AlertDescription>
                  {isApiError(rotate.error)
                    ? rotate.error.message
                    : "Rotasi gagal. Coba lagi."}
                </AlertDescription>
              </Alert>
            )}

            {confirming ? (
              <Alert>
                <TriangleAlertIcon aria-hidden />
                <AlertTitle>Buat API key baru?</AlertTitle>
                <AlertDescription>
                  <p>
                    Key lama langsung ditolak. Request dari server kamu akan
                    gagal (401) sampai key baru dipasang.
                  </p>
                  <div className="mt-3 flex flex-wrap gap-2">
                    <Button
                      size="sm"
                      variant="destructive"
                      disabled={rotate.isPending}
                      onClick={() => {
                        rotate.mutate();
                      }}
                    >
                      {rotate.isPending ? "Membuat..." : "Ya, buat key baru"}
                    </Button>
                    <Button
                      size="sm"
                      variant="outline"
                      disabled={rotate.isPending}
                      onClick={() => {
                        setConfirming(false);
                        rotate.reset();
                      }}
                    >
                      Batal
                    </Button>
                  </div>
                </AlertDescription>
              </Alert>
            ) : (
              <Button
                variant="outline"
                className="self-start"
                disabled={isPending}
                onClick={() => {
                  setConfirming(true);
                }}
              >
                <RefreshCwIcon aria-hidden />
                Rotasi API key
              </Button>
            )}
          </>
        )}
      </CardContent>
    </Card>
  );
}
