import {
  CircleCheckIcon,
  ClockAlertIcon,
  ReceiptTextIcon,
  Undo2Icon,
} from "lucide-react";
import type { LucideIcon } from "lucide-react";
import type { ReactNode } from "react";
import { Link } from "react-router";

import { Button } from "@/components/ui/button";
import {
  Card,
  CardContent,
  CardDescription,
  CardFooter,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import { formatDateTime } from "@/lib/datetime";
import { formatIDR } from "@/lib/money";
import type { CheckoutPayment } from "@/lib/payment-api";
import { cn } from "@/lib/utils";

interface View {
  icon: LucideIcon;
  title: string;
  description: string;
  tone: string;
}

const success = "text-emerald-700 dark:text-emerald-400";
const muted = "text-muted-foreground";

/**
 * Judul per keadaan invoice. `paid` dan `refunded` dibedakan menurut pembayarnya: invoice yang
 * dibayar akun lain cukup dikabarkan sudah ditutup, tanpa detail milik orang lain.
 */
function viewOf(invoice: CheckoutPayment): View {
  switch (invoice.status) {
    case "pending":
      return {
        icon: ReceiptTextIcon,
        title: "Menunggu pembayaran",
        description: "Dibayar dengan saldo wallet PayWaySim-mu.",
        tone: muted,
      };
    case "expired":
      return {
        icon: ClockAlertIcon,
        title: "Masa bayar habis",
        description:
          "Invoice ini tidak bisa dibayar lagi. Minta tautan baru ke merchant.",
        tone: "text-amber-700 dark:text-amber-400",
      };
    case "paid":
      return invoice.paid_by_me
        ? {
            icon: CircleCheckIcon,
            title: "Sudah kamu bayar",
            description:
              "Pembayaran ini sudah tercatat; saldo tidak dipotong lagi.",
            tone: success,
          }
        : {
            icon: CircleCheckIcon,
            title: "Invoice sudah dibayar",
            description:
              "Invoice ini sudah dibayar akun lain. Hubungi merchant bila ini tagihanmu.",
            tone: muted,
          };
    case "refunded":
      return invoice.paid_by_me
        ? {
            icon: Undo2Icon,
            title: "Dana sudah dikembalikan",
            description:
              "Merchant me-refund pembayaran ini; saldonya sudah kembali ke wallet-mu.",
            tone: success,
          }
        : {
            icon: Undo2Icon,
            title: "Invoice sudah ditutup",
            description: "Invoice ini sudah dibayar lalu di-refund merchant.",
            tone: muted,
          };
  }
}

/**
 * Invoice di halaman bayar. `children` adalah aksi untuk invoice `pending` (tombol bayar, T3.6b);
 * keadaan lain sudah final, jadi hanya diberi jalan kembali ke dashboard.
 */
export function CheckoutCard({
  invoice,
  children,
}: {
  invoice: CheckoutPayment;
  children?: ReactNode;
}) {
  const view = viewOf(invoice);
  const Icon = view.icon;
  const pending = invoice.status === "pending";

  return (
    <Card>
      {/* aria-live: pembaca layar mengumumkan saat status berubah (mis. pending → paid). */}
      <CardHeader aria-live="polite">
        <CardTitle className="flex items-center gap-2">
          <Icon aria-hidden className={cn("size-5", view.tone)} />
          {view.title}
        </CardTitle>
        <CardDescription>{view.description}</CardDescription>
      </CardHeader>
      <CardContent className="flex flex-col gap-4">
        <dl className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-6 gap-y-2 text-sm">
          <dt className="text-muted-foreground">Merchant</dt>
          <dd className="font-medium break-words">{invoice.merchant_name}</dd>
          {invoice.description !== null && (
            <>
              <dt className="text-muted-foreground">Keterangan</dt>
              <dd className="break-words">{invoice.description}</dd>
            </>
          )}
          <dt className="text-muted-foreground">Nominal</dt>
          <dd className="text-lg font-semibold tabular-nums">
            {formatIDR(invoice.amount)}
          </dd>
          {pending && (
            <>
              <dt className="text-muted-foreground">Bayar sebelum</dt>
              <dd>
                <time dateTime={invoice.expires_at}>
                  {formatDateTime(invoice.expires_at)}
                </time>
              </dd>
            </>
          )}
          {invoice.paid_by_me && invoice.paid_at !== null && (
            <>
              <dt className="text-muted-foreground">Dibayar</dt>
              <dd>
                <time dateTime={invoice.paid_at}>
                  {formatDateTime(invoice.paid_at)}
                </time>
              </dd>
            </>
          )}
          <dt className="text-muted-foreground">ID invoice</dt>
          <dd>
            <code className="text-xs break-all">{invoice.payment_id}</code>
          </dd>
        </dl>
        {pending && children}
      </CardContent>
      {!pending && (
        <CardFooter>
          <Button asChild>
            <Link to="/user">Kembali ke dashboard</Link>
          </Button>
        </CardFooter>
      )}
    </Card>
  );
}
