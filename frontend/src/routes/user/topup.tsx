import { useQuery } from "@tanstack/react-query";
import { CircleAlertIcon } from "lucide-react";
import { useState } from "react";
import { Link, useSearchParams } from "react-router";

import { QueryError } from "@/components/query-error";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Skeleton } from "@/components/ui/skeleton";
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";
import { TopupForm } from "@/components/wallet/topup-form";
import type { TopupMethod } from "@/components/wallet/topup-form";
import { TopupReceipt } from "@/components/wallet/topup-receipt";
import { configQuery } from "@/lib/config-api";
import type { SimulatedTopup } from "@/lib/wallet-api";

/** `?via=simulated` memilih jalur simulasi (tautan "Top-up Simulasi" di dashboard). */
const SIMULATED_VIA = "simulated";

/**
 * Jalur yang dipakai: hanya dari jalur yang menyala menurut `/config`. URL yang meminta jalur
 * mati diabaikan. `null` bila keduanya mati.
 */
function pickMethod(
  via: string | null,
  features: { midtrans_topup: boolean; simulated_topup: boolean },
): TopupMethod | null {
  if (via === SIMULATED_VIA && features.simulated_topup) return "simulated";
  if (features.midtrans_topup) return "midtrans";
  return features.simulated_topup ? "simulated" : null;
}

export function TopupPage() {
  const config = useQuery(configQuery());
  const [params, setParams] = useSearchParams();
  const [result, setResult] = useState<{
    receipt: SimulatedTopup;
    replayed: boolean;
  } | null>(null);

  return (
    <section className="flex max-w-xl flex-col gap-6">
      <h1 className="text-2xl font-semibold tracking-tight">Top-up Saldo</h1>
      {config.isPending ? (
        <Skeleton aria-label="Memuat pilihan top-up" className="h-80" />
      ) : config.isError ? (
        <QueryError
          title="Pilihan top-up gagal dimuat"
          error={config.error}
          onRetry={() => {
            void config.refetch();
          }}
        />
      ) : result !== null ? (
        <TopupReceipt
          receipt={result.receipt}
          replayed={result.replayed}
          onAgain={() => {
            setResult(null);
          }}
        />
      ) : (
        <TopupChooser
          method={pickMethod(params.get("via"), config.data.features)}
          bothEnabled={
            config.data.features.midtrans_topup &&
            config.data.features.simulated_topup
          }
          canSimulate={config.data.features.simulated_topup}
          setMethod={(m) => {
            setParams(m === "simulated" ? { via: SIMULATED_VIA } : {}, {
              replace: true,
            });
          }}
          onSimulated={(receipt, replayed) => {
            setResult({ receipt, replayed });
          }}
        />
      )}
    </section>
  );
}

function TopupChooser({
  method,
  bothEnabled,
  canSimulate,
  setMethod,
  onSimulated,
}: {
  method: TopupMethod | null;
  bothEnabled: boolean;
  canSimulate: boolean;
  setMethod: (m: TopupMethod) => void;
  onSimulated: (receipt: SimulatedTopup, replayed: boolean) => void;
}) {
  if (method === null) {
    return (
      <Alert>
        <CircleAlertIcon aria-hidden />
        <AlertTitle>Top-up sedang tidak tersedia</AlertTitle>
        <AlertDescription>
          <p>Server ini tidak menyalakan top-up Midtrans maupun simulasi.</p>
          <Button asChild variant="outline" size="sm" className="mt-2">
            <Link to="/user">Kembali ke dashboard</Link>
          </Button>
        </AlertDescription>
      </Alert>
    );
  }
  return (
    <Card>
      <CardContent className="flex flex-col gap-6">
        {bothEnabled && (
          <ToggleGroup
            type="single"
            variant="outline"
            aria-label="Metode top-up"
            className="w-full"
            value={method}
            onValueChange={(value) => {
              // Klik ulang item aktif mengirim "": tetap di jalur yang sama.
              if (value === "midtrans" || value === "simulated") {
                setMethod(value);
              }
            }}
          >
            <ToggleGroupItem value="midtrans" className="flex-1">
              Midtrans
            </ToggleGroupItem>
            <ToggleGroupItem value="simulated" className="flex-1">
              Simulasi
            </ToggleGroupItem>
          </ToggleGroup>
        )}
        {/* key: ganti jalur = form baru (nominal, error, dan Idempotency-Key tidak terbawa). */}
        <TopupForm
          key={method}
          method={method}
          canSimulate={canSimulate}
          onUseSimulated={() => {
            setMethod("simulated");
          }}
          onSimulated={onSimulated}
        />
      </CardContent>
    </Card>
  );
}
