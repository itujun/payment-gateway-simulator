import { zodResolver } from "@hookform/resolvers/zod";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import {
  CircleAlertIcon,
  FlaskConicalIcon,
  ShieldCheckIcon,
} from "lucide-react";
import { useState } from "react";
import { useForm } from "react-hook-form";

import { FormAlert } from "@/components/form/form-alert";
import { TextField } from "@/components/form/text-field";
import {
  Alert,
  AlertAction,
  AlertDescription,
  AlertTitle,
} from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { FieldGroup } from "@/components/ui/field";
import { useIdempotencyKey } from "@/hooks/use-idempotency-key";
import { useServerError } from "@/hooks/use-server-error";
import { ErrorCode, isApiError } from "@/lib/api-error";
import { redirectTo } from "@/lib/browser";
import { configKeys } from "@/lib/config-api";
import { formatIDR } from "@/lib/money";
import type { Money } from "@/lib/money";
import {
  MAX_TOPUP_RUPIAH,
  MIN_TOPUP_RUPIAH,
  TOPUP_PRESETS,
  topupSchema,
} from "@/lib/topup-schema";
import type { TopupInput, TopupValues } from "@/lib/topup-schema";
import { createTopup, simulateTopup, walletKeys } from "@/lib/wallet-api";
import type { SimulatedTopup } from "@/lib/wallet-api";

export type TopupMethod = "midtrans" | "simulated";

const thousands = new Intl.NumberFormat("id-ID", { maximumFractionDigits: 0 });
const rupiah = (n: number) => formatIDR(String(n) as Money);

const unavailable: Record<TopupMethod, string> = {
  midtrans: "Top-up Midtrans sedang tidak tersedia di server ini.",
  simulated: "Top-up simulasi sedang tidak tersedia di server ini.",
};

/**
 * Form nominal untuk dua jalur top-up:
 * - Midtrans: `POST /wallet/topup` lalu browser pindah ke halaman pembayaran Midtrans. Saldo baru
 *   bertambah setelah Midtrans mengonfirmasi pembayaran (halaman status, T3.4c).
 * - Simulasi: `POST /wallet/topup/simulated` dengan Idempotency-Key, saldo langsung bertambah,
 *   lalu `onSimulated` menampilkan struk.
 * 404 berarti fiturnya dimatikan setelah `/config` terakhir dibaca: config dimuat ulang supaya
 * pilihan yang tidak ada lagi ikut hilang.
 */
export function TopupForm({
  method,
  canSimulate,
  onUseSimulated,
  onSimulated,
}: {
  method: TopupMethod;
  /** Jalur simulasi menyala: ditawarkan saat Midtrans sedang bermasalah. */
  canSimulate: boolean;
  onUseSimulated: () => void;
  onSimulated: (receipt: SimulatedTopup, replayed: boolean) => void;
}) {
  const form = useForm<TopupInput, unknown, TopupValues>({
    resolver: zodResolver(topupSchema),
    defaultValues: { amount: "" },
  });
  const serverError = useServerError(form, (err) =>
    isApiError(err, ErrorCode.ValidationError) ? "amount" : undefined,
  );
  const [gatewayDown, setGatewayDown] = useState(false);
  const idempotency = useIdempotencyKey();
  const queryClient = useQueryClient();

  const onError = (err: unknown) => {
    if (isApiError(err, ErrorCode.NotFound)) {
      void queryClient.invalidateQueries({ queryKey: configKeys.all });
      form.setError("root.server", {
        type: "server",
        message: unavailable[method],
      });
      return;
    }
    serverError.handle(err);
  };

  const midtrans = useMutation({
    mutationFn: ({ amount }: TopupValues) => createTopup(amount),
    // Tombol tetap "Memproses..." sampai browser benar-benar pindah ke Midtrans.
    onSuccess: (topup) => {
      redirectTo(topup.redirect_url);
    },
    onError: (err) => {
      if (isApiError(err, ErrorCode.PaymentGatewayError)) {
        setGatewayDown(true);
        return;
      }
      onError(err);
    },
  });

  const simulate = useMutation({
    // Key yang sama selama nominal sama: kiriman ulang setelah 409/503/jaringan putus tidak
    // menambah saldo dua kali.
    mutationFn: ({ amount }: TopupValues) =>
      simulateTopup(amount, idempotency.keyFor({ amount })),
    onSuccess: ({ receipt, replayed }) => {
      idempotency.reset();
      // Saldo dan riwayat dibaca ulang dari server, tidak dihitung di browser.
      void queryClient.invalidateQueries({ queryKey: walletKeys.all });
      onSimulated(receipt, replayed);
    },
    onError: (err) => {
      idempotency.settle(err);
      onError(err);
    },
  });

  const busy = midtrans.isPending || midtrans.isSuccess || simulate.isPending;
  const simulated = method === "simulated";

  return (
    <form
      noValidate
      onSubmit={(e) => {
        void form.handleSubmit((values) => {
          setGatewayDown(false);
          if (simulated) simulate.mutate(values);
          else midtrans.mutate(values);
        })(e);
      }}
    >
      <FieldGroup>
        {simulated ? (
          <Alert>
            <FlaskConicalIcon aria-hidden />
            <AlertTitle>Mode simulasi (demo)</AlertTitle>
            <AlertDescription>
              Saldo langsung bertambah tanpa pembayaran sungguhan. Jalur
              cadangan bila Midtrans Sandbox tidak bisa dipakai.
            </AlertDescription>
          </Alert>
        ) : (
          <Alert>
            <ShieldCheckIcon aria-hidden />
            <AlertTitle>Bayar lewat Midtrans Sandbox</AlertTitle>
            <AlertDescription>
              Kamu akan diarahkan ke halaman pembayaran Midtrans. Saldo
              bertambah setelah Midtrans mengonfirmasi pembayaran, bukan saat
              tombol ditekan.
            </AlertDescription>
          </Alert>
        )}

        {gatewayDown && (
          <Alert variant="destructive">
            <CircleAlertIcon aria-hidden />
            <AlertTitle>Midtrans sedang tidak dapat dihubungi</AlertTitle>
            <AlertDescription>
              {canSimulate
                ? "Coba lagi beberapa saat lagi, atau pakai top-up simulasi untuk demo."
                : "Coba lagi beberapa saat lagi."}
            </AlertDescription>
            {canSimulate && (
              <AlertAction>
                <Button
                  type="button"
                  size="sm"
                  variant="outline"
                  onClick={() => {
                    setGatewayDown(false);
                    onUseSimulated();
                  }}
                >
                  Pakai simulasi
                </Button>
              </AlertAction>
            )}
          </Alert>
        )}
        <FormAlert
          message={serverError.message}
          retryIn={serverError.retryIn}
        />

        <TextField
          control={form.control}
          name="amount"
          label="Nominal (Rp)"
          inputMode="numeric"
          autoComplete="off"
          placeholder="50.000"
          description={`Rupiah utuh, ${rupiah(MIN_TOPUP_RUPIAH)} sampai ${rupiah(MAX_TOPUP_RUPIAH)}.`}
        />
        <div
          role="group"
          aria-label="Nominal cepat"
          className="flex flex-wrap gap-2"
        >
          {TOPUP_PRESETS.map((n) => (
            <Button
              key={n}
              type="button"
              size="sm"
              variant="outline"
              disabled={busy}
              onClick={() => {
                form.setValue("amount", thousands.format(n), {
                  shouldValidate: true,
                });
              }}
            >
              {rupiah(n)}
            </Button>
          ))}
        </div>

        <Button type="submit" disabled={busy || serverError.retryIn > 0}>
          {busy
            ? "Memproses..."
            : simulated
              ? "Top-up simulasi"
              : "Lanjut ke pembayaran"}
        </Button>
      </FieldGroup>
    </form>
  );
}
