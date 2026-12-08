import type { UseFormReturn } from "react-hook-form";

import { FormAlert } from "@/components/form/form-alert";
import { TextField } from "@/components/form/text-field";
import { Button } from "@/components/ui/button";
import { FieldGroup } from "@/components/ui/field";
import { formatIDR } from "@/lib/money";
import type { TransferInput, TransferValues } from "@/lib/transfer-schema";
import type { Wallet } from "@/lib/wallet-api";

/**
 * Langkah 1: isi tujuan dan nominal. Belum ada request; `onReview` membuka langkah ringkasan.
 * Wallet sendiri ditolak di sini bila `GET /wallet` sudah dimuat; server tetap menolaknya
 * (`SELF_TRANSFER`) bila belum.
 */
export function TransferForm({
  form,
  wallet,
  serverMessage,
  retryIn,
  onReview,
}: {
  form: UseFormReturn<TransferInput, unknown, TransferValues>;
  wallet?: Wallet;
  serverMessage?: string;
  retryIn: number;
  onReview: (values: TransferValues) => void;
}) {
  return (
    <form
      noValidate
      onSubmit={(e) => {
        void form.handleSubmit((values) => {
          if (values.to_wallet_id === wallet?.id) {
            form.setError(
              "to_wallet_id",
              {
                type: "self",
                message: "Tidak bisa transfer ke wallet sendiri",
              },
              { shouldFocus: true },
            );
            return;
          }
          onReview(values);
        })(e);
      }}
    >
      <FieldGroup>
        <FormAlert message={serverMessage} retryIn={retryIn} />
        <TextField
          control={form.control}
          name="to_wallet_id"
          label="Nomor wallet tujuan"
          autoComplete="off"
          spellCheck={false}
          placeholder="0193b8a0-0000-7000-8000-000000000000"
          className="font-mono"
          description="Minta ke penerima: nomor ini ada di dashboard-nya, seperti nomor rekening."
        />
        <TextField
          control={form.control}
          name="amount"
          label="Nominal (Rp)"
          inputMode="decimal"
          autoComplete="off"
          placeholder="50.000"
          description={
            wallet === undefined
              ? "Contoh: 50.000 atau 50.000,50."
              : `Contoh: 50.000 atau 50.000,50. Saldo kamu ${formatIDR(wallet.balance)}.`
          }
        />
        <Button type="submit" disabled={retryIn > 0}>
          Lanjut
        </Button>
      </FieldGroup>
    </form>
  );
}
